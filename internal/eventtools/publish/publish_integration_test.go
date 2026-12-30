//go:build integration

package publish_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/publish/scenario"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func same(t *testing.T, got, want any) {
	t.Helper()
	if g, w := fmt.Sprint(got), fmt.Sprint(want); g != w {
		t.Fatalf("got  %s\nwant %s", g, w)
	}
}

func news(change func(*contracts.CardNews)) contracts.CardNews {
	made := contracts.CardNews{
		What: "World opens access to its network.", Why: "Fees reach the token.", Link: rows.LinkOrigin, Verified: true,
		Source: contracts.CardSource{ItemID: "ITM-1", SourceID: "WEB", Class: "PRIMARY", URL: "https://www.World.org/news?a=1&b=2"},
		At:     testkit.Now().Add(-time.Hour), Precision: rows.PrecisionExact,
	}
	if change != nil {
		change(&made)
	}
	return made
}

func (p past) follow(reason string, change func(*contracts.CardNews), event record.Record) contracts.CardVerdict {
	p.t.Helper()
	verdict := p.Announce(news(func(n *contracts.CardNews) {
		n.Link = rows.LinkStateUpdate
		if change != nil {
			change(n)
		}
	}), event)
	same(p.t, verdict.Reason, reason)
	return verdict
}

type past struct {
	*scenario.World
	t *testing.T
}

func begun(t *testing.T) past {
	t.Helper()
	w := scenario.New(t)
	verdict := w.Announce(news(nil), record.Record{
		"class": "MAJOR", "certainty": "HIGH", "tokens_mentioned": []any{scenario.Token}, "event_state": "APPROVED", "state_verified": true,
	})
	same(t, verdict, contracts.CardVerdict{Published: true, Reason: "QUEUED", Version: 1, NotBefore: testkit.Now()})
	return past{w, t}
}

func TestTheFirstCardIsFiveShortLines(t *testing.T) {
	w := begun(t)
	card, message := w.Stored()[0], w.Messages()[0]
	same(t, card.Body.Text, "MAJOR · World (WLD) · official source\nWorld opens access to its network.\n"+
		"Why it matters: Fees reach the token.\nworld.org · 23 Dec 23:00 UTC · deep report in about 30 minutes")
	same(t, *card.Body.Source, rows.CardLink{Text: "world.org", URL: "https://www.World.org/news?a=1&b=2"})
	same(t, []any{card.Kind, card.Class, card.TokenIDs, card.Immediate, len(card.Body.RichMessage), len(card.AnalysisIDs)},
		[]any{"FIRST", "MAJOR", "[world:WLD]", true, 0, 0})
	same(t, []any{message.Status, message.NextAttemptAt, message.ChatID, w.Outbox.Woken},
		[]any{"PENDING", testkit.Now(), scenario.AlertsChat, 1})
	for _, gone := range []string{"assessment", "beneficiaries"} {
		if card.Evidence[gone] != nil {
			t.Errorf("the card freezes %s", gone)
		}
	}
}

func TestAnUnconfirmedCardSaysSo(t *testing.T) {
	w := scenario.New(t)
	w.Announce(news(func(n *contracts.CardNews) {
		n.Source.Class, n.Precision = "SOCIAL_LEAD", rows.PrecisionDay
	}), record.Record{"class": "STRUCTURAL_SHOCK", "certainty": "LOW", "tokens_mentioned": []any{"uniswap:UNI", "UNRESOLVED:ZZZ", "aave:AAVE", "world:WLD"}})
	same(t, w.Stored()[0].Body.Text, "SHOCK, unconfirmed · Uniswap (UNI), ZZZ, Aave (AAVE) +1 · X post\n"+
		"World opens access to its network.\nWhy it matters: Fees reach the token.\n"+
		"Not confirmed: the event itself; no reliable source has confirmed it\nworld.org · 23 Dec 2026 · deep report in about 30 minutes")
}

func TestARateLimitHoldsOrdinaryUpdatesAndWhatTheyReplaceIsKept(t *testing.T) {
	w := begun(t)
	w.Send()
	free := testkit.Now().Add(15 * time.Minute)
	w.Wait(60)
	live := func(n *contracts.CardNews) { n.What = "The network is live." }
	same(t, w.follow("QUEUED_RATE_LIMIT", live, record.Record{"event_state": "LIVE", "state_verified": true}).NotBefore, free)
	same(t, w.follow("ALREADY_QUEUED", live, nil).Published, false)
	flow := func(n *contracts.CardNews) { n.What = "Money flows." }
	w.follow("QUEUED_RATE_LIMIT", flow, record.Record{"event_state": "MONEY_FLOWING", "state_verified": true})
	cards, messages := w.Stored(), w.Messages()
	same(t, []any{messages[1].Status, messages[2].Status}, []any{"SUPERSEDED", "PENDING"})
	same(t, cards[2].Body.Text, "UPDATE · MAJOR · World (WLD) · official source\nThe network is live.\nMoney flows.\n"+
		"Why it matters: Fees reach the token.\nworld.org · 23 Dec 23:00 UTC")
	w.Wait(3600)
	w.Send()
	w.follow("NO_MATERIAL_CHANGE", flow, nil)
	w.Wait(900)
	w.follow("UPDATE_QUEUED", nil, record.Record{"class": "STRUCTURAL_SHOCK"})
}

func TestALowerClassOrAnUnverifiedStageIsNoUpdate(t *testing.T) {
	w := begun(t)
	w.Send()
	w.follow("NO_MATERIAL_CHANGE", nil, record.Record{"class": "MATERIAL"})
	w.follow("NO_MATERIAL_CHANGE", nil, record.Record{"event_state": "LIVE", "state_verified": false})
	w.follow("STALE", func(n *contracts.CardNews) { n.KnownBefore = true }, record.Record{"class": "STRUCTURAL_SHOCK"})
	same(t, len(w.Stored()), 1)
}

func TestAClassThatTheReaderWasNeverToldIsToldLater(t *testing.T) {
	w := begun(t)
	w.Send()
	w.Wait(3600)
	w.follow("STALE", func(n *contracts.CardNews) { n.KnownBefore = true }, record.Record{"class": "STRUCTURAL_SHOCK"})
	w.follow("UPDATE_QUEUED", nil, record.Record{"class": "STRUCTURAL_SHOCK"})
	w.follow("ALREADY_QUEUED", nil, nil)
	w.SQL(`UPDATE tank.telegram_messages SET status = 'FAILED', error = 'HTTP 502' WHERE event_id = $1 AND card_version = 2`, scenario.Event)
	w.follow("UPDATE_QUEUED", nil, nil)
}

func TestTheClassOfTheReportIsNotToldAgain(t *testing.T) {
	report := func(w past, class, status string) {
		w.SQL(`INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, event_id, status, content, created_at, message_id, sent_at)
VALUES ('OUT', 'ANSWER', 'report:' || $1::text || ':0', $2, $1, $3::text, jsonb_build_object('text', 'x', 'class', $4::text), $5,
  CASE WHEN $3::text = 'SENT' THEN 900 END, CASE WHEN $3::text = 'SENT' THEN $5::timestamptz END)`,
			scenario.Event, scenario.AlertsChat, status, class, w.Clock.Now())
	}
	for _, c := range []struct{ told, status, now, reason string }{
		{"STRUCTURAL_SHOCK", "SENT", "STRUCTURAL_SHOCK", "NO_MATERIAL_CHANGE"},
		{"STRUCTURAL_SHOCK", "PENDING", "STRUCTURAL_SHOCK", "NO_MATERIAL_CHANGE"},
		{"STRUCTURAL_SHOCK", "FAILED", "STRUCTURAL_SHOCK", "UPDATE_QUEUED"},
		{"MATERIAL", "SENT", "MAJOR", "UPDATE_QUEUED"},
		{"MATERIAL", "SENT", "MATERIAL", "NO_MATERIAL_CHANGE"},
	} {
		w := begun(t)
		w.Send()
		w.Wait(3600)
		report(w, c.told, c.status)
		w.Wait(3600)
		w.follow(c.reason, nil, record.Record{"class": c.now})
	}
}

func TestARiseAfterAFindingToldLowGivesAnUpdate(t *testing.T) {
	w := begun(t)
	w.Send()
	w.Wait(3600)
	w.SQL(`INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, event_id, status, content, created_at)
VALUES ('OUT', 'ANSWER', 'finding:S1:c1:0', $2, $1, 'PENDING', '{"text": "x", "class": "LOW"}', $3)`, scenario.Event, scenario.AlertsChat, w.Clock.Now())
	w.Wait(3600)
	w.follow("NO_MATERIAL_CHANGE", nil, record.Record{"class": "LOW"})
	w.follow("UPDATE_QUEUED", nil, record.Record{"class": "MATERIAL"})
}

func TestACardWithoutAnOfficialSourceSaysSo(t *testing.T) {
	for _, c := range []struct {
		verified        bool
		certainty, line string
	}{
		{false, "MEDIUM", "\nNot confirmed: no official source for this yet\n"},
		{false, "HIGH", "\nNot confirmed: no official source for this yet\n"},
		{true, "MEDIUM", "\nNot confirmed: likely, but not proven\n"},
		{true, "HIGH", ""},
	} {
		w := scenario.New(t)
		w.Announce(news(func(n *contracts.CardNews) { n.Verified = c.verified }), record.Record{"class": "MAJOR", "certainty": c.certainty})
		if text := w.Stored()[0].Body.Text; !strings.Contains(text, c.line) || c.line == "" && strings.Contains(text, "Not confirmed") {
			t.Errorf("%+v: %s", c, text)
		}
	}
}

func TestACardAboutAnOldFactSaysHowOldItIs(t *testing.T) {
	for age, shown := range map[time.Duration]string{
		30 * time.Hour: " · 1 day old\n", 16*24*time.Hour + 16*time.Hour: " · 16 days old\n",
	} {
		w := scenario.New(t)
		since := testkit.Now().Add(-age)
		w.Announce(news(func(n *contracts.CardNews) { n.At, n.OldSince = since, &since }), record.Record{"class": "MAJOR", "certainty": "HIGH"})
		if text := w.Stored()[0].Body.Text; !strings.HasPrefix(text, "MAJOR · official source"+shown) {
			t.Error(text)
		}
	}
}

func TestACardNamesTheAuthorOfAPost(t *testing.T) {
	w := scenario.New(t)
	w.Announce(news(func(n *contracts.CardNews) {
		n.Source = contracts.CardSource{ItemID: "ITM-1", SourceID: "S29", Class: "SOCIAL_LEAD", URL: "https://x.com/tier10k/status/1", Author: "tier10k"}
	}), record.Record{"class": "MAJOR", "certainty": "HIGH"})
	card := w.Stored()[0]
	same(t, *card.Body.Source, rows.CardLink{Text: "@tier10k on X", URL: "https://x.com/tier10k/status/1"})
	if !strings.Contains(card.Body.Text, "\n@tier10k on X · 23 Dec 23:00 UTC · ") {
		t.Fatal(card.Body.Text)
	}
}

func TestADenialIsSentAtOnceAndOnce(t *testing.T) {
	w := begun(t)
	w.Send()
	w.Wait(60)
	denied := record.Record{"lifecycle": "INVALIDATED"}
	denial := func(n *contracts.CardNews) { n.Link, n.What = rows.LinkDenial, "World denies it." }
	w.follow("INVALIDATED", nil, denied)
	verdict := w.follow("UPDATE_QUEUED", denial, denied)
	same(t, verdict.NotBefore, w.Clock.Now())
	if text := w.Stored()[1].Body.Text; !strings.HasPrefix(text, "UPDATE · DENIED · MAJOR · World (WLD) · official source\nWorld denies it.\n") {
		t.Fatal(text)
	}
	w.follow("NO_MATERIAL_CHANGE", denial, denied)
}

func TestAResolvedMilestoneIsToldOnce(t *testing.T) {
	w := begun(t)
	w.Send()
	w.ConfirmMilestone()
	w.Wait(3600)
	w.follow("UPDATE_QUEUED", nil, nil)
	w.Send()
	w.Wait(3600)
	w.follow("NO_MATERIAL_CHANGE", nil, nil)
}

func TestTheCardOfASurvivorContinuesTheStoryOfTheAbsorbedEvent(t *testing.T) {
	w := begun(t)
	w.Send()
	w.Wait(3600)
	w.SQL(`UPDATE tank.events SET lifecycle = 'MERGED', merged_into = $2 WHERE event_id = $1`, scenario.Event, scenario.Survivor)
	w.SQL(`UPDATE tank.events SET class = 'MAJOR', major_at = $2, stage = 'APPROVED', stage_verified = true WHERE event_id = $1`,
		scenario.Survivor, testkit.Now())
	announce := func(kind rows.EvidenceLink) contracts.CardVerdict {
		var verdict contracts.CardVerdict
		w.InTx(func(ctx context.Context, tx store.Tx) (err error) {
			call := w.Call("report_event", record.Record{})
			call.EventID = scenario.Survivor
			verdict, err = w.Cards.Announce(ctx, tx, call, news(func(n *contracts.CardNews) { n.Link = kind }))
			return err
		})
		return verdict
	}
	same(t, announce(rows.LinkStateUpdate).Reason, "NO_MATERIAL_CHANGE")
	w.SQL(`UPDATE tank.events SET class = 'STRUCTURAL_SHOCK' WHERE event_id = $1`, scenario.Survivor)
	same(t, announce(rows.LinkStateUpdate).Reason, "UPDATE_QUEUED")
	var kind string
	var reply int64
	scenario.Must(t, w.Admin.QueryRow(testkit.Context(t), `SELECT c.kind, m.reply_to FROM tank.cards c JOIN tank.telegram_messages m
USING (event_id) WHERE c.event_id = $1 AND m.card_version = c.version`, scenario.Survivor).Scan(&kind, &reply))
	same(t, []any{kind, reply}, []any{"UPDATE", *w.Messages()[0].MessageID})
	class, err := w.Cards.ShownClass(testkit.Context(t), w.Store, scenario.Survivor)
	scenario.Must(t, err)
	same(t, *class, "MAJOR")
}

func TestAnUnsentCardLeavesNoTrace(t *testing.T) {
	w := scenario.New(t)
	w.Outbox.Err = errors.New("the outbox is down")
	w.ChangeEvent(record.Record{"class": "MAJOR"})
	call := w.Call("report_event", record.Record{})
	call.EventID = scenario.Event
	err := w.Store.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
		_, err := w.Cards.Announce(ctx, tx, call, news(nil))
		return err
	})
	if err == nil || len(w.Logs.Lines) != 0 || w.Outbox.Woken != 0 {
		t.Fatal(err, w.Logs.Lines, w.Outbox.Woken)
	}
	cards, err := eventsdb.Cards(testkit.Context(t), w.Store, scenario.Event)
	scenario.Must(t, err)
	same(t, len(cards), 0)
}
