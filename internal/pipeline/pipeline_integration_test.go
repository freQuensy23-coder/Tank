//go:build integration

package pipeline

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const nearcore = "https://github.com/near/nearcore/releases.atom"

func outage(context.Context, string, string) (float64, contracts.Usage, error) {
	return 0, contracts.Usage{}, fault.Wrap(fault.HTTPStatusError, nil, "private text")
}

func TestFilterKeepsOrRemovesAndWakesTheRouter(t *testing.T) {
	w := newWorld(t)
	w.scores(map[string]float64{"good": 0.5, "bad": 0.49})
	w.item("good", "S30", "good", unscored)
	w.item("bad", "S30", "bad", unscored)
	w.item("no-text", "S30", "no-text", unscored, func(item *rows.Item) { item.ContentHash = nil })
	w.item("bypass", "S01", "bypass")
	w.settle()
	same(t, w.state("good"), "WITH_AGENT - NEW_SESSION - 0")
	same(t, w.state("bad"), "FILTERED_OUT BELOW_CUTOFF - - 0")
	same(t, w.state("no-text"), "NEW - - - 0")
	same(t, w.state("bypass"), "WITH_AGENT - NEW_SESSION - 0")
	same(t, w.paid("good"), "1 10 1")
	same(t, w.paid("bypass"), "0 0 0")
	if item := w.get("bad"); *item.Relevance != 0.49 || !item.ScoredAt.Equal(testkit.Now()) {
		t.Fatal(*item.Relevance, item.ScoredAt)
	}
	if touched := w.cards.take(); strings.Count(touched, "good") != 2 || strings.Count(touched, "bad") != 1 {
		t.Fatal(touched)
	}
}

func TestPort_filter_item_outlasts_a_decision_one_outage_then_routes_the_item(t *testing.T) {
	w := newWorld(t)
	w.onScore(outage)
	w.item("i", "S30", "i", unscored)
	for _, delay := range []int{15, 30, 60, 120, 240, 480, 900, 900} {
		w.settle()
		if wait := w.get("i").NextAttemptAt.Sub(w.env.Clock.Now()); wait != time.Duration(delay)*time.Second {
			t.Fatal(wait, delay)
		}
		w.env.Clock.Advance(time.Duration(delay) * time.Second)
	}
	same(t, w.state("i"), "NEW HTTPStatusError - - 8")
	w.scores(map[string]float64{"i": 0.9})
	w.settle()
	same(t, w.state("i"), "WITH_AGENT - NEW_SESSION - 0")
}

func TestFilterAndRouterGiveUpAfterThirtyFailures(t *testing.T) {
	w := newWorld(t)
	w.onScore(func(context.Context, string, string) (float64, contracts.Usage, error) {
		return 0, contracts.Usage{TokensIn: 5}, fault.Value("private text")
	})
	w.event("e", "aave", time.Hour)
	w.item("filter", "S30", "x", unscored)
	w.item("route", "S30", "Aave")
	for range 29 {
		w.settle()
		w.env.Clock.Advance(15 * time.Minute)
	}
	same(t, w.state("filter"), "NEW ValueError - - 29")
	same(t, w.state("route"), "NEW ValueError - - 29")
	w.cards.take()
	w.settle()
	same(t, w.state("filter"), "EXPIRED ValueError - - 30")
	same(t, w.state("route"), "EXPIRED ValueError - - 30")
	same(t, w.paid("filter"), "30 150 0")
	same(t, w.paid("route"), "30 150 0")
	if touched := w.cards.take(); !strings.Contains(touched, "filter") || !strings.Contains(touched, "route") {
		t.Fatal(touched)
	}
}

func TestAnswersOfAnExpiredItemAreForgotten(t *testing.T) {
	w := newWorld(t)
	w.event("a", "aave", time.Hour)
	w.event("b", "aave", time.Hour)
	w.item("i", "S30", "Aave")
	w.exec(`UPDATE tank.items SET attempts = 28 WHERE item_id = 'i'`)
	w.onScore(func(ctx context.Context, _, text string) (float64, contracts.Usage, error) {
		if text == "b" {
			return outage(ctx, "", "")
		}
		return 0.9, contracts.Usage{TokensIn: 1}, nil
	})
	w.settle()
	same(t, w.state("i"), "NEW HTTPStatusError - - 29")
	same(t, fmt.Sprint(len(w.p.answers)), "1")
	w.env.Clock.Advance(15 * time.Minute)
	w.settle()
	same(t, w.state("i"), "EXPIRED HTTPStatusError - - 30")
	same(t, fmt.Sprint(len(w.p.answers)), "0")
}

func TestFilterDecisionIsOneTransactionAndLosesToASettledItem(t *testing.T) {
	w := newWorld(t)
	w.scores(map[string]float64{"i": 0.1})
	w.item("i", "S30", "i", unscored)
	w.cards.refuse(errors.New("private text"))
	filter{w.p}.Do(w.ctx(), w.get("i"))
	same(t, w.state("i"), "NEW - - - 0")
	same(t, w.paid("i"), "0 0 0")
	w.cards.refuse(nil)
	w.item("j", "S30", "j", unscored)
	w.onScore(func(context.Context, string, string) (float64, contracts.Usage, error) {
		w.exec(`UPDATE tank.items SET status = 'EXPIRED', outcome = 'x' WHERE item_id = 'j'`)
		return 0.1, contracts.Usage{}, nil
	})
	filter{w.p}.Do(w.ctx(), w.get("j"))
	same(t, w.state("j"), "EXPIRED x - - 0")
}

func TestPort_routing_requires_calibration_only_with_candidates(t *testing.T) {
	w := newWorld(t)
	w.thresholds("routing_cutoff: null")
	w.event("a", "aave", time.Hour)
	w.item("related", "S30", "Aave")
	w.item("unrelated", "S30", "x")
	w.settle()
	same(t, w.state("related"), "NEW ConfigurationError - - 1")
	same(t, w.state("unrelated"), "WITH_AGENT - NEW_SESSION - 0")
	same(t, w.model.take(), "")
}

func TestPort_filter_requires_calibration(t *testing.T) {
	w := newWorld(t)
	w.thresholds("filter_cutoff: null")
	w.item("i", "S30", "i", unscored)
	w.settle()
	same(t, w.state("i"), "NEW ConfigurationError - - 1")
	same(t, w.model.take(), "")
}

func TestScoresArePaidOnceAndNoWinnerIsChosenFromSomeOfThem(t *testing.T) {
	w := newWorld(t)
	for _, id := range []string{"a", "b", "c"} {
		w.event(id, "aave", time.Hour)
	}
	w.item("i", "S30", "Aave")
	w.onScore(func(ctx context.Context, _, text string) (float64, contracts.Usage, error) {
		if text == "b" {
			return outage(ctx, "", "")
		}
		return 0.9, contracts.Usage{TokensIn: 10, TokensOut: 1}, nil
	})
	w.settle()
	same(t, w.state("i"), "NEW HTTPStatusError - - 1")
	same(t, w.paid("i"), "2 20 2")
	w.model.take()
	w.exec(`UPDATE tank.events SET statement = 'c changed' WHERE event_id = 'c'`)
	w.env.Clock.Advance(15 * time.Second)
	w.scores(map[string]float64{"b": 0.95, "c changed": 0.1})
	w.settle()
	if asked := w.model.take(); asked != "b c changed" && asked != "c changed b" {
		t.Fatal(asked)
	}
	same(t, w.state("i"), "WITH_AGENT - ADDED b 0")
	same(t, w.paid("i"), "4 40 4")
	same(t, fmt.Sprint(w.get("i").Route.Scores, w.get("i").Route.Candidates), "map[a:0.9 b:0.95 c:0.1] [a b c]")
	if len(w.p.answers) != 0 {
		t.Fatal("answers of a routed item are kept")
	}
}

func TestPort_candidate_questions_overlap_outside_of_transactions(t *testing.T) {
	w := newWorld(t)
	for _, id := range []string{"a", "b", "c"} {
		w.event(id, "aave", time.Hour)
	}
	w.item("i", "S30", "Aave")
	var arrived sync.WaitGroup
	arrived.Add(3)
	w.onScore(func(_ context.Context, _, text string) (float64, contracts.Usage, error) {
		arrived.Done()
		arrived.Wait()
		if open := w.list(`SELECT query FROM pg_stat_activity WHERE datname = current_database() AND state LIKE 'idle in transaction%'`, nil); open != "" {
			t.Error("a transaction is open during a model call:", open)
		}
		return map[string]float64{"a": 0.95, "b": 0.95, "c": 0.9}[text], contracts.Usage{}, nil
	})
	w.settle()
	same(t, w.state("i"), "WITH_AGENT - ADDED a 0")
}

func TestPanickingCallFailsTheAttempt(t *testing.T) {
	w := newWorld(t)
	w.event("a", "aave", time.Hour)
	w.item("i", "S30", "Aave")
	w.onScore(func(context.Context, string, string) (float64, contracts.Usage, error) { panic("private text") })
	var log bytes.Buffer
	w.p.Log = slog.New(slog.NewTextHandler(&log, nil))
	w.settle()
	same(t, w.state("i"), "NEW Panic - - 1")
	if text := log.String(); !strings.Contains(text, "class=Panic at=pipeline_integration_test.go:") || strings.Contains(text, "private") {
		t.Fatal(text)
	}
}

func TestEventThatMergesOrClosesWhileItIsScored(t *testing.T) {
	for _, c := range []struct {
		name, want, asked string
		change            func(w *world)
	}{
		{"merged", "WITH_AGENT - ADDED b 0", "a", func(w *world) { w.lifecycle("a", "MERGED", ptr("b")) }},
		{"merged into a closed one", "WITH_AGENT - NEW_SESSION - 0", "a", func(w *world) {
			w.lifecycle("a", "MERGED", ptr("b"))
			w.lifecycle("b", "CLOSED", nil)
		}},
		{"closed", "WITH_AGENT - ADDED c 0", "a c", func(w *world) {
			w.lifecycle("a", "CLOSED", nil)
			w.event("c", "aave", time.Hour)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			w.event("a", "aave", time.Hour)
			w.event("b", "near", 48*time.Hour)
			w.item("i", "S30", "Aave")
			var once sync.Once
			w.onScore(func(context.Context, string, string) (float64, contracts.Usage, error) {
				once.Do(func() { c.change(w) })
				return 0.9, contracts.Usage{TokensIn: 1}, nil
			})
			w.settle()
			same(t, w.state("i"), c.want)
			same(t, w.model.take(), c.asked)
			if c.name == "merged" {
				same(t, string(w.message("i")), `{"kind":"ITEM_ADDED","item_id":"i","event_id":"b"}`)
				same(t, w.list(`SELECT event_id FROM tank.events WHERE last_news_at = @now::timestamptz`, pgx.NamedArgs{"now": testkit.Now()}), "b")
			}
		})
	}
}

func TestRouterWaitsForAMergeInProgressAndFollowsIt(t *testing.T) {
	w := newWorld(t)
	w.event("a", "aave", time.Hour)
	w.event("b", "near", time.Hour)
	w.item("i", "S30", "Aave")
	w.scores(map[string]float64{"a": 0.9})
	must(t, w.env.Store.InTx(w.ctx(), func(ctx context.Context, tx store.Tx) error {
		if _, err := eventsdb.Lock(ctx, tx, "a", "b"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE tank.events SET lifecycle = 'MERGED', merged_into = 'b' WHERE event_id = 'a'`); err != nil {
			return err
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			w.p.router.Do(w.ctx(), w.get("i"))
		}()
		t.Cleanup(func() { <-done })
		testkit.Eventually(t, patience, func() bool {
			return w.list(`SELECT 'yes' FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`, nil) != ""
		})
		return nil
	}))
	testkit.Eventually(t, patience, func() bool { return w.state("i") == "WITH_AGENT - ADDED b 0" })
}

func TestJoiningOnlyRaisesTheTimeOfTheLastNews(t *testing.T) {
	w := newWorld(t)
	w.event("a", "aave", time.Hour)
	w.item("i", "S30", "Aave")
	w.onScore(func(context.Context, string, string) (float64, contracts.Usage, error) {
		w.exec(`UPDATE tank.events SET last_news_at = $1`, testkit.Now().Add(time.Minute))
		return 0.9, contracts.Usage{}, nil
	})
	w.settle()
	same(t, w.state("i"), "WITH_AGENT - ADDED a 0")
	same(t, w.list(`SELECT event_id FROM tank.events WHERE last_news_at = @now::timestamptz`,
		pgx.NamedArgs{"now": testkit.Now().Add(time.Minute)}), "a")
}

func TestNewsOfAnEventWhoseSessionFailedOpensANewSessionOfTheSameEvent(t *testing.T) {
	w := newWorld(t)
	w.scores(map[string]float64{"e": 0.9})
	w.event("e", "aave", time.Hour)
	fail := func(session string) {
		w.exec(`UPDATE tank.agent_sessions SET status = 'FAILED', status_reason = 'x', closed_at = $2 WHERE session_id = $1`, session, w.env.Clock.Now())
	}
	fail("s-e")
	w.item("i", "S30", "Aave")
	w.settle()
	same(t, w.state("i"), "WITH_AGENT - ADDED e 0")
	second := *w.get("i").SessionID
	same(t, w.session(second), "OPEN")
	same(t, w.list(`SELECT event_id FROM tank.agent_sessions WHERE status = 'OPEN'`, nil), "e")
	same(t, string(w.message("i")), `{"kind":"ITEM_ADDED","item_id":"i","event_id":"e"}`)
}

func TestInstrumentNewsFollowsTheEventWhoseSessionFailed(t *testing.T) {
	w := newWorld(t)
	w.event("e", "elixir", time.Hour)
	change := func(id, symbol string) {
		body := `{"after": {"base": "ELX", "status": "cancel_only", "symbol": "` + symbol + `", "venue": "kraken"}, "before": {"base": "ELX", "status": "online", "symbol": "` + symbol + `", "venue": "kraken"}}`
		w.item(id, "S14", symbol+" change", func(item *rows.Item) { item.Body = &body })
	}
	change("prior", "ELXUSD")
	w.exec(`UPDATE tank.agent_sessions SET status = 'FAILED', status_reason = 'x', closed_at = $1 WHERE session_id = 's-e'`, w.env.Clock.Now())
	w.exec(`UPDATE tank.items SET status = 'FAILED', outcome = 'SESSION_FAILED', session_id = 's-e', event_id = 'e', route = '{"decision": "NEW_SESSION"}' WHERE item_id = 'prior'`)
	change("next", "ELXEUR")
	w.settle()
	same(t, w.state("next"), "WITH_AGENT - ADDED e 0")
	same(t, w.list(`SELECT event_id FROM tank.agent_sessions WHERE status = 'OPEN'`, nil), "e")
}

func TestItemSettledDuringScoringChangesNothing(t *testing.T) {
	w := newWorld(t)
	w.event("a", "aave", time.Hour)
	w.item("i", "S30", "Aave")
	w.onScore(func(context.Context, string, string) (float64, contracts.Usage, error) {
		w.exec(`UPDATE tank.items SET status = 'FAILED', outcome = 'x' WHERE item_id = 'i'`)
		return 0.9, contracts.Usage{TokensIn: 3}, nil
	})
	w.settle()
	same(t, w.state("i"), "FAILED x - - 0")
	same(t, w.paid("i"), "1 3 0")
	same(t, w.list(`SELECT event_id FROM tank.events WHERE last_news_at = @now::timestamptz`, pgx.NamedArgs{"now": testkit.Now()}), "")
	same(t, w.list(`SELECT dedup_key FROM tank.agent_messages`, nil), "")
}

func TestFailedTransactionLeavesNothingAndIsRepeatedWithoutPayingAgain(t *testing.T) {
	w := newWorld(t)
	w.event("a", "aave", time.Hour)
	w.item("i", "S30", "Aave")
	w.scores(map[string]float64{"a": 0.9})
	w.cards.refuse(errors.New("private text"))
	item := w.get("i")
	w.p.router.Do(w.ctx(), item)
	same(t, w.state("i"), "NEW - - - 0")
	same(t, w.list(`SELECT dedup_key FROM tank.agent_messages`, nil), "")
	w.cards.refuse(nil)
	w.p.router.Do(w.ctx(), item)
	same(t, w.state("i"), "WITH_AGENT - ADDED a 0")
	same(t, w.model.take(), "a")
	same(t, w.list(`SELECT dedup_key FROM tank.agent_messages`, nil), "item:i")
}

func TestStoppedCallCostsNoAttempt(t *testing.T) {
	w := newWorld(t)
	w.event("a", "aave", time.Hour)
	w.item("filter", "S30", "x", unscored)
	w.item("route", "S30", "Aave")
	var asked sync.WaitGroup
	asked.Add(2)
	w.onScore(func(ctx context.Context, _, _ string) (float64, contracts.Usage, error) {
		asked.Done()
		<-ctx.Done()
		return 0, contracts.Usage{}, ctx.Err()
	})
	w.run(asked.Wait)
	same(t, w.state("filter"), "NEW - - - 0")
	same(t, w.state("route"), "NEW - - - 0")
	w.scores(map[string]float64{"x": 0.9, "a": 0.9})
	w.settle()
	same(t, w.state("filter"), "WITH_AGENT - NEW_SESSION - 0")
	same(t, w.state("route"), "WITH_AGENT - ADDED a 0")
}

func TestLostLockStopsThePipeline(t *testing.T) {
	w := newWorld(t)
	close(w.lost)
	if err := w.p.Run(w.ctx()); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestDrainFinishesTheWorkInHand(t *testing.T) {
	w := newWorld(t)
	must(t, w.p.Drain(w.ctx()))
	w = newWorld(t)
	w.event("a", "aave", time.Hour)
	w.item("i", "S30", "Aave")
	asked, release := make(chan struct{}), make(chan struct{})
	w.onScore(func(context.Context, string, string) (float64, contracts.Usage, error) {
		close(asked)
		<-release
		return 0.9, contracts.Usage{}, nil
	})
	w.run(func() {
		<-asked
		expired, cancel := context.WithCancel(w.ctx())
		cancel()
		if err := w.p.Drain(expired); !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
		w.item("next", "S30", "x")
		close(release)
		must(t, w.p.Drain(w.ctx()))
	})
	same(t, w.state("i"), "WITH_AGENT - ADDED a 0")
	same(t, w.state("next"), "NEW - - - 0")
}

func TestOnlyOneItemIsRoutedAtATime(t *testing.T) {
	w := newWorld(t)
	w.event("a", "aave", time.Hour)
	for i := range 10 {
		w.item(fmt.Sprint("i", i), "S30", "Aave")
	}
	var mu sync.Mutex
	running, most := 0, 0
	w.onScore(func(context.Context, string, string) (float64, contracts.Usage, error) {
		mu.Lock()
		running++
		most = max(most, running)
		mu.Unlock()
		defer func() {
			mu.Lock()
			defer mu.Unlock()
			running--
		}()
		w.list(`SELECT pg_sleep(0.02)::text`, nil)
		return 0.9, contracts.Usage{}, nil
	})
	w.settle()
	same(t, w.list(`SELECT DISTINCT concat(status, session_id) FROM tank.items`, nil), "WITH_AGENTs-a")
	if most != 1 {
		t.Fatal(most)
	}
}

func TestEventFoundDuringScoringIsAskedWhenTheChosenOneCloses(t *testing.T) {
	w := newWorld(t)
	w.event("a", "aave", time.Hour)
	w.event("b", "aave", time.Hour)
	w.item("i", "S30", "Aave")
	var once sync.Once
	w.onScore(func(_ context.Context, _, text string) (float64, contracts.Usage, error) {
		once.Do(func() {
			w.env.Clock.Advance(10 * time.Second)
			w.lifecycle("a", "CLOSED", nil)
			w.exec(`UPDATE tank.events SET last_news_at = $1 WHERE event_id = 'b'`, w.env.Clock.Now())
			w.event("c", "aave", 0)
		})
		return map[string]float64{"a": 0.9, "b": 0.7, "c": 0.8}[text], contracts.Usage{}, nil
	})
	w.settle()
	same(t, w.state("i"), "WITH_AGENT - ADDED c 0")
	same(t, fmt.Sprint(w.get("i").Route.Candidates), "[b c]")
}

func TestFilterAnswerSurvivesAFailedTransaction(t *testing.T) {
	w := newWorld(t)
	w.scores(map[string]float64{"i": 0.9})
	w.item("i", "S30", "i", unscored)
	w.cards.refuse(errors.New("private text"))
	filter{w.p}.Do(w.ctx(), w.get("i"))
	same(t, w.model.take(), "i")
	w.cards.refuse(nil)
	w.settle()
	same(t, w.model.take(), "")
	same(t, w.state("i"), "WITH_AGENT - NEW_SESSION - 0")
	same(t, w.paid("i"), "1 10 1")
	same(t, fmt.Sprint(len(w.p.answers)), "0")
}

func TestPort_answers_received_before_a_cancellation_are_counted_and_kept(t *testing.T) {
	w := newWorld(t)
	for _, id := range []string{"a", "b", "c"} {
		w.event(id, "aave", time.Hour)
	}
	w.item("i", "S30", "Aave")
	ctx, cancel := context.WithCancel(w.ctx())
	var answered sync.WaitGroup
	answered.Add(2)
	w.onScore(func(ctx context.Context, _, text string) (float64, contracts.Usage, error) {
		if text == "b" {
			answered.Wait()
			cancel()
			return 0, contracts.Usage{}, ctx.Err()
		}
		answered.Done()
		return map[string]float64{"a": 0.95, "c": 0.9}[text], contracts.Usage{TokensIn: 10}, nil
	})
	w.p.router.Do(ctx, w.get("i"))
	same(t, w.state("i"), "NEW - - - 0")
	same(t, w.paid("i"), "2 20 0")
	w.model.take()
	w.scores(map[string]float64{"b": 0.95})
	w.settle()
	same(t, w.model.take(), "b")
	same(t, w.state("i"), "WITH_AGENT - ADDED a 0")
	same(t, w.paid("i"), "3 30 1")
}

func (w *world) story(id string) string {
	w.t.Helper()
	item := w.get(id)
	if item.EventID == nil {
		w.t.Fatal("no story of", id, w.state(id))
	}
	return *item.EventID
}

func TestANewStoryIsWrittenFromTheArticle(t *testing.T) {
	w := newWorld(t)
	w.item("title", "S30", "  Worldcoin\n wins ")
	w.item("text", "S30", "", func(item *rows.Item) { item.Body = ptr(strings.Repeat("word ", 100)) })
	w.item("address", "S30", "", func(item *rows.Item) { item.URL = ptr("https://example.org/a") })
	w.env.Clock.Advance(time.Minute)
	w.settle()
	for id, want := range map[string]string{
		"title": `Worldcoin wins|{world:WLD}|[{"name": "Worldcoin", "role": "SUBJECT", "entity_id": "world"}]`,
		"text":  strings.Repeat("word ", 60) + "|{}|[]", "address": "https://example.org/a|{}|[]",
	} {
		same(t, w.list(`SELECT concat_ws('|', e.statement, e.token_ids::text, e.entities::text) FROM tank.items i
JOIN tank.events e USING (event_id) JOIN tank.agent_sessions s ON s.session_id = i.session_id AND s.event_id = e.event_id
WHERE i.item_id = @id AND e.lifecycle = 'OPEN' AND e.known_at = i.observed_at AND e.last_news_at = @now::timestamptz`,
			pgx.NamedArgs{"id": id, "now": w.env.Clock.Now()}), want)
	}
}

func TestTheSecondArticleJoinsWhileTheFirstIsInResearch(t *testing.T) {
	w := newWorld(t)
	w.scores(map[string]float64{"Aave is hacked": 0.9})
	w.item("first", "S30", "Aave is hacked")
	w.settle()
	w.taken()
	w.item("second", "S30", "Hack of Aave")
	w.settle()
	same(t, w.state("second"), "WITH_AGENT - ADDED "+w.story("first")+" 0")
	same(t, w.story("second"), w.story("first"))
	same(t, *w.get("second").SessionID, *w.get("first").SessionID)
}

func TestTwoTagsOfOneRepositoryAreOneStory(t *testing.T) {
	w := newWorld(t)
	w.scores(map[string]float64{"2.14.0-rc.7": 0.9})
	w.item("a", "S25", "2.14.0-rc.7", from(nearcore))
	w.item("b", "S25", "crates-0.38.0-rc.7", from(nearcore))
	w.item("bare", "S25", "2.14.0-rc.8", from(nearcore))
	w.exec(`UPDATE tank.items SET meta = '{}' WHERE item_id = 'bare'`)
	w.settle()
	same(t, w.list(`SELECT count(DISTINCT event_id) || ' ' || count(DISTINCT session_id) || ' ' || count(*) FROM tank.items`, nil), "1 1 3")
}

func TestAnArticleWithThreeProjectsIsFoundByEachOfThem(t *testing.T) {
	w := newWorld(t)
	const statement = "Aave, Uniswap and Worldcoin open one market"
	w.scores(map[string]float64{statement: 0.9})
	w.item("all", "S30", statement)
	w.settle()
	for _, name := range []string{"Aave", "Uniswap", "Worldcoin"} {
		w.item(name, "S30", name+" opens a market")
	}
	w.settle()
	for _, name := range []string{"Aave", "Uniswap", "Worldcoin"} {
		same(t, w.story(name), w.story("all"))
	}
}

func TestTheNewestFortyCandidatesAreAskedEightAtATime(t *testing.T) {
	w := newWorld(t)
	for i := range 45 {
		w.event(fmt.Sprintf("e%02d", 44-i), "aave", time.Duration(i+1)*time.Hour)
	}
	w.item("i", "S30", "Aave")
	var log bytes.Buffer
	w.p.Log = slog.New(slog.NewTextHandler(&log, nil))
	var mu sync.Mutex
	running, most := 0, 0
	w.onScore(func(ctx context.Context, _, _ string) (float64, contracts.Usage, error) {
		mu.Lock()
		running++
		most = max(most, running)
		full := most == routingCalls
		mu.Unlock()
		for !full {
			if err := (clock.System{}).Sleep(ctx, time.Millisecond); err != nil {
				return 0, contracts.Usage{}, err
			}
			mu.Lock()
			full = most == routingCalls
			mu.Unlock()
		}
		mu.Lock()
		running--
		mu.Unlock()
		return 0.1, contracts.Usage{}, nil
	})
	w.settle()
	candidates := w.get("i").Route.Candidates
	if most != 8 || len(candidates) != 40 || candidates[0] != "e05" || candidates[39] != "e44" {
		t.Fatal(most, candidates)
	}
	if !strings.Contains(log.String(), "item_id=i left_out=5") {
		t.Fatal(log.String())
	}
}

func TestAnOfficialNoticeGoesBeforeWaitingMediaArticles(t *testing.T) {
	w := newWorld(t)
	media := func(item *rows.Item) { item.Priority = 2 }
	w.item("media-1", "S30", "Markets rise", media)
	w.item("media-2", "S30", "Markets fall", media)
	w.settle()
	w.item("exploit", "S01", "Funds were stolen")
	w.settle()
	same(t, w.list(`SELECT dedup_key || ' ' || priority FROM tank.agent_messages ORDER BY priority, id`, nil),
		"item:exploit 2 | item:media-1 3 | item:media-2 3")
}
