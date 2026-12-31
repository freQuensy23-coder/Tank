//go:build integration

package decide_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/scenario"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	address = "https://example.org/launch"
	queued  = `{"alert":"QUEUED","recorded":true}`
	none    = `{"alert":"NONE","recorded":true}`
	already = "A decision about this news is already recorded"
	handed  = `{"handed_to":"` + scenario.OtherStatement + `","recorded":false}`
)

func alert(text string) record.Record {
	return record.Record{
		"decision": "SEND", "text": text, "source_url": address, "reason": "The release is official.",
		"statement": "World opened access",
	}
}

func silence() record.Record {
	return record.Record{"decision": "DO_NOT_SEND", "reason": "Same facts.", "statement": "World opened access"}
}

func same(target string) record.Record {
	args := silence()
	args["same_story_as"] = target
	return args
}

func with(args record.Record, key string, value any) record.Record {
	args = record.CloneRecord(args)
	args[key] = value
	return args
}

func withArticle(t *testing.T) *scenario.World {
	t.Helper()
	w := scenario.New(t)
	w.AddArticle(scenario.Article)
	return w
}

func about(w *scenario.World, args any) contracts.ToolCall {
	w.T.Helper()
	return scenario.OnArticle(w.Call("decide", args), scenario.Article)
}

func ended(w *scenario.World, call contracts.ToolCall, want string) {
	w.T.Helper()
	if got := w.Run(call); got.Status != rows.ToolOK || got.Text != want || !got.EndsTurn {
		w.T.Fatalf("%+v, want %s", got, want)
	}
}

func item(w *scenario.World, id string) rows.Item {
	w.T.Helper()
	found, err := newsdb.Get(testkit.Context(w.T), w.Store, id)
	scenario.Must(w.T, err)
	return *found
}

func addMilestone(w *scenario.World, id string, status rows.MilestoneStatus) {
	w.T.Helper()
	now := w.Clock.Now()
	made := rows.Milestone{
		MilestoneID: id, EventID: scenario.Event, Text: "Vote ends", DueAt: now, Status: status, CreatedAt: now,
	}
	if status == rows.MilestoneFired {
		made.FiredAt = &now
	}
	w.InTx(func(ctx context.Context, tx store.Tx) error { return eventsdb.AddMilestone(ctx, tx, made) })
}

func TestSendRecordsTheDecisionAndQueuesOneAlert(t *testing.T) {
	w := withArticle(t)
	ended(w, about(w, with(alert("World opened access."), "token_ids", []any{scenario.Token})), queued)
	made := w.Decisions(scenario.Event)[0]
	if !made.Send || *made.Text != "World opened access." || *made.SourceURL != address || *made.ItemID != scenario.Article ||
		made.Reason != "The release is official." || made.NewsKey != contracts.KeyItem(scenario.Article, 0) ||
		made.MilestoneID != nil || made.Model != "model" || made.PromptVersion != "prompt" || made.Build != "build" ||
		!made.CreatedAt.Equal(w.Clock.Now()) || *made.Delivery != rows.TelegramPending {
		t.Fatalf("%+v", made)
	}
	message, err := telegramdb.ByKey(testkit.Context(t), w.Store, rows.TelegramKeyAlert(made.DecisionID))
	scenario.Must(t, err)
	if message.Kind != rows.TelegramAlert || message.ChatID != scenario.AlertChat || *message.DecisionID != made.DecisionID ||
		*message.EventID != scenario.Event || w.Count("telegram_messages") != 1 || w.Outbox.Woken != 1 {
		t.Fatalf("%+v", message)
	}
	story := w.Event(scenario.Event)
	if story.Statement != "World opened access" || !slices.Equal(story.TokenIDs, []string{scenario.Token}) {
		t.Fatalf("%+v", story)
	}
	if item(w, scenario.Article).Status != rows.ItemDone || !slices.Equal(w.Ops.Articles, []string{scenario.Article}) {
		t.Fatal(item(w, scenario.Article).Status, w.Ops.Articles)
	}
}

func TestDoNotSendRecordsTheReasonAlone(t *testing.T) {
	w := withArticle(t)
	w.SQL(`UPDATE tank.events SET token_ids = ARRAY['world:WLD'] WHERE event_id = $1`, scenario.Event)
	ended(w, about(w, silence()), none)
	made := w.Decisions(scenario.Event)[0]
	if made.Send || made.Text != nil || made.SourceURL != nil || made.Reason != "Same facts." || made.Delivery != nil {
		t.Fatalf("%+v", made)
	}
	if w.Count("telegram_messages") != 0 || w.Outbox.Woken != 0 || item(w, scenario.Article).Status != rows.ItemDone {
		t.Fatal(w.Outbox.Woken, item(w, scenario.Article).Status)
	}
	if tokens := w.Event(scenario.Event).TokenIDs; !slices.Equal(tokens, []string{scenario.Token}) {
		t.Fatalf("tokens that were not given have changed: %v", tokens)
	}
	w.AddArticle(scenario.Second)
	ended(w, scenario.OnArticle(w.Call("decide", with(silence(), "token_ids", []any{})), scenario.Second), none)
	if tokens := w.Event(scenario.Event).TokenIDs; len(tokens) != 0 {
		t.Fatal(tokens)
	}
}

func TestEveryRefusalLeavesTheTurnOpen(t *testing.T) {
	w := withArticle(t)
	w.SQL(`UPDATE tank.events SET lifecycle = 'CLOSED' WHERE event_id = $1`, scenario.Other)
	w.AddArticle(scenario.Second)
	w.SQL(`UPDATE tank.items SET route = '{"handed_from": "EVT-3"}' WHERE item_id = $1`, scenario.Second)
	w.SQL(`INSERT INTO tank.events (event_id, statement, token_ids, entities, lifecycle, known_at, last_news_at)
SELECT 'EVT-00000000000000000000000003', 'x', '{}', '[]', 'OPEN', known_at, last_news_at FROM tank.events WHERE event_id = $1`,
		scenario.Event)
	article := func(call contracts.ToolCall) contracts.ToolCall { return scenario.OnArticle(call, scenario.Article) }
	moved := func(call contracts.ToolCall) contracts.ToolCall { return scenario.OnArticle(call, scenario.Second) }
	question := func(call contracts.ToolCall) contracts.ToolCall { return scenario.OnQuestion(call, 7) }
	date := func(call contracts.ToolCall) contracts.ToolCall { return scenario.OnMilestone(call, "MST-1") }
	const (
		third     = "EVT-00000000000000000000000003"
		parts     = "SEND needs text and source_url"
		nothing   = "DO_NOT_SEND takes no text and no source_url; put what the operators should know into reason"
		complete  = "source_url must be a complete web address"
		onArticle = "Only an article can be handed to another story"
	)
	sent := alert("World opened access.")
	for _, c := range []struct {
		on   func(contracts.ToolCall) contracts.ToolCall
		args record.Record
		want string
	}{
		{article, with(sent, "text", nil), parts},
		{article, with(sent, "source_url", nil), parts},
		{article, with(silence(), "text", "x"), nothing},
		{article, with(silence(), "source_url", address), nothing},
		{article, with(sent, "source_url", "example.org/launch"), complete},
		{article, with(sent, "source_url", "ftp://example.org/launch"), complete},
		{article, with(sent, "source_url", "https:///launch"), complete},
		{article, with(sent, "source_url", "https://:443/launch"), complete},
		{article, with(sent, "source_url", "javascript:alert(1)"), complete},
		{article, with(sent, "text", " \n\t "), "text is empty"},
		{article, with(sent, "text", "\x00"), "text is empty"},
		{article, with(sent, "same_story_as", third), "same_story_as goes only with DO_NOT_SEND"},
		{question, same(third), onArticle},
		{date, same(third), onArticle},
		{article, same(scenario.Event), "same_story_as names the story of this session"},
		{article, same(scenario.Other), "This story is closed. Decide about the news here"},
		{moved, same(third), "This article was already handed to this story. Decide about it here"},
		{question, silence(), "This turn answers a reader. Use decide here only to send a message"},
	} {
		w.RefusedCall(c.want, c.on(w.Call("decide", c.args)))
	}
	if w.Count("decisions") != 0 || w.Count("telegram_messages") != 0 || w.Event(scenario.Event).Statement != scenario.Statement {
		t.Fatal("a refused call left something")
	}
	ended(w, about(w, sent), queued)
}

func TestTheSecondDecisionAboutOneNewsEndsTheTurn(t *testing.T) {
	w := withArticle(t)
	ended(w, about(w, silence()), none)
	ended(w, about(w, alert("World opened access.")), `{"error":"`+already+`","recorded":false}`)
	if w.Count("decisions") != 1 || w.Count("telegram_messages") != 0 {
		t.Fatal(w.Decisions(scenario.Event))
	}
	w.AddArticle(scenario.Second)
	ended(w, scenario.OnArticle(w.Call("decide", alert("The vote has ended.")), scenario.Second), queued)
}

func TestAnAnswerToAReaderMaySendOneMessage(t *testing.T) {
	w := withArticle(t)
	asked := func(args any) contracts.ToolCall { return scenario.OnQuestion(w.Call("decide", args), 7) }
	if got := w.Run(asked(alert("The vote has ended."))); got.Text != queued || got.EndsTurn {
		t.Fatalf("%+v", got)
	}
	w.RefusedCall(already, asked(alert("The vote has ended.")))
	made := w.Decisions(scenario.Event)
	if len(made) != 1 || made[0].NewsKey != contracts.KeyQuestion(7) || made[0].ItemID != nil {
		t.Fatalf("%+v", made)
	}
	if item(w, scenario.Article).Status != rows.ItemWithAgent || len(w.Ops.Articles) != 0 || w.Count("telegram_messages") != 1 {
		t.Fatal(item(w, scenario.Article).Status, w.Ops.Articles)
	}
}

func TestADecisionAboutADateIsShownToTheOperators(t *testing.T) {
	w := withArticle(t)
	addMilestone(w, "MST-1", rows.MilestoneFired)
	ended(w, scenario.OnMilestone(w.Call("decide", silence()), "MST-1"), none)
	if !slices.Equal(w.Notices.Dates, []string{"Vote ends: World opened access"}) || len(w.Ops.Articles) != 0 {
		t.Fatal(w.Notices.Dates, w.Ops.Articles)
	}
	if made := w.Decisions(scenario.Event)[0]; *made.MilestoneID != "MST-1" || made.ItemID != nil {
		t.Fatalf("%+v", made)
	}
}

func TestADoubleStoryIsMergedIntoTheOther(t *testing.T) {
	w := withArticle(t)
	ended(w, about(w, same(scenario.Other)), handed)
	story, moved := w.Event(scenario.Event), item(w, scenario.Article)
	if story.Lifecycle != rows.LifecycleMerged || *story.MergedInto != scenario.Other || story.Statement != scenario.Statement {
		t.Fatalf("%+v", story)
	}
	if *moved.EventID != scenario.Other || *moved.SessionID != scenario.OtherSession || moved.Status != rows.ItemWithAgent ||
		moved.Route.HandedFrom != scenario.Event {
		t.Fatalf("%+v %+v", moved, moved.Route)
	}
	if w.Count("decisions") != 0 || !slices.Equal(w.Sessions.Whole, []bool{true}) {
		t.Fatal(w.Sessions.Whole)
	}
	if got := w.Run(about(w, silence())); !strings.Contains(got.Text, "was merged into another event") {
		t.Fatalf("%+v", got)
	}
}

func TestOneArticleLeavesAStoryThatHasSentAnAlert(t *testing.T) {
	w := withArticle(t)
	addMilestone(w, "MST-1", rows.MilestoneArmed)
	ended(w, about(w, alert("World opened access.")), queued)
	w.AddArticle(scenario.Second)
	other := func(args any) contracts.ToolCall { return scenario.OnArticle(w.Call("decide", args), scenario.Second) }
	ended(w, other(same(scenario.Other)), handed)
	if story := w.Event(scenario.Event); story.Lifecycle != rows.LifecycleOpen || story.Statement != "World opened access" {
		t.Fatalf("%+v", story)
	}
	if len(w.Decisions(scenario.Event)) != 1 || len(w.Milestones(scenario.Event)) != 1 ||
		len(w.Decisions(scenario.Other)) != 0 || len(w.Milestones(scenario.Other)) != 0 {
		t.Fatal("the alert or the date has moved with the article")
	}
	kept, moved := item(w, scenario.Article), item(w, scenario.Second)
	if *kept.EventID != scenario.Event || *moved.EventID != scenario.Other || *moved.SessionID != scenario.OtherSession ||
		moved.Route.HandedFrom != scenario.Event || !slices.Equal(w.Sessions.Whole, []bool{false}) {
		t.Fatalf("%+v %+v", kept, moved)
	}
	ended(w, other(silence()), `{"error":"This article was already handed to another story","recorded":false}`)
}

func TestTenEqualCallsAtOnceSendOneAlert(t *testing.T) {
	w := withArticle(t)
	var calls []contracts.ToolCall
	for range 10 {
		calls = append(calls, about(w, alert("World opened access.")))
	}
	ctx, texts := testkit.Context(t), make([]string, len(calls))
	var group sync.WaitGroup
	for i, call := range calls {
		group.Go(func() {
			got, err := w.Tools.Dispatch(ctx, call, scenario.Write(call))
			if err != nil || !got.EndsTurn {
				t.Errorf("%+v, %v", got, err)
			}
			texts[i] = got.Text
		})
	}
	group.Wait()
	slices.Sort(texts)
	if texts[0] != queued || !strings.Contains(texts[1], already) {
		t.Fatal(texts)
	}
	if w.Count("decisions") != 1 || w.Count("telegram_messages") != 1 {
		t.Fatal(w.Count("decisions"), w.Count("telegram_messages"))
	}
}

func TestAnAnswerLostAfterTheCommitIsGivenAgain(t *testing.T) {
	w := withArticle(t)
	call, lost := about(w, alert("World opened access.")), errors.New("the process has ended")
	broken := func(context.Context, store.Tx, contracts.ToolResult) error { return lost }
	if _, err := w.Tools.Dispatch(testkit.Context(t), call, broken); !errors.Is(err, lost) || w.Count("decisions") != 0 {
		t.Fatal(err, w.Count("decisions"))
	}
	ended(w, call, queued)
	ended(w, call, queued)
	again := about(w, alert("World opened access."))
	ended(w, again, `{"error":"`+already+`","recorded":false}`)
	if w.Count("decisions") != 1 || w.Count("telegram_messages") != 1 {
		t.Fatal(w.Count("decisions"), w.Count("telegram_messages"))
	}
}

func TestTheTextIsKeptAsItWasWritten(t *testing.T) {
	w := scenario.New(t)
	for i, text := range []string{
		`<b>World</b> & "co" <script>`, "Vote ended \U0001F680\nTurnout: 61%", strings.Repeat("\U0001F680", 900), "x",
	} {
		id := fmt.Sprintf("ITM-%026d", i+1)
		w.AddArticle(id)
		ended(w, scenario.OnArticle(w.Call("decide", alert(text)), id), queued)
		if made := w.Decisions(scenario.Event); *made[len(made)-1].Text != text {
			t.Fatalf("%q", *made[len(made)-1].Text)
		}
		w.Clock.Advance(time.Second)
	}
	w.AddArticle("ITM-9")
	long := scenario.OnArticle(w.Call("decide", alert(strings.Repeat("x", 901))), "ITM-9")
	w.RefusedCall("$.text: 901 characters, at most 900", long)
}

func TestAFailureOfAnyStepLeavesNothing(t *testing.T) {
	broken := errors.New("lost")
	for name, c := range map[string]struct {
		breaks func(w *scenario.World)
		args   record.Record
		date   bool
	}{
		"outbox":   {func(w *scenario.World) { w.Outbox.Err = broken }, alert("World opened access."), false},
		"ops card": {func(w *scenario.World) { w.Ops.Err = broken }, alert("World opened access."), false},
		"sessions": {func(w *scenario.World) { w.Sessions.Err = broken }, same(scenario.Other), false},
		"notice":   {func(w *scenario.World) { w.Notices.Err = broken }, silence(), true},
	} {
		t.Run(name, func(t *testing.T) {
			w := withArticle(t)
			addMilestone(w, "MST-1", rows.MilestoneFired)
			c.breaks(w)
			call := about(w, c.args)
			if c.date {
				call = scenario.OnMilestone(w.Call("decide", c.args), "MST-1")
			}
			if got := w.Run(call); got.Status != rows.ToolError || got.EndsTurn {
				t.Fatalf("%+v", got)
			}
			story, article := w.Event(scenario.Event), item(w, scenario.Article)
			if w.Count("decisions") != 0 || w.Count("telegram_messages") != 0 || w.Outbox.Woken != 0 ||
				story.Statement != scenario.Statement || story.Lifecycle != rows.LifecycleOpen ||
				article.Status != rows.ItemWithAgent || *article.EventID != scenario.Event {
				t.Fatalf("%+v %+v", story, article)
			}
		})
	}
}
