//go:build integration

package tokensheet_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func (w *world) replay(c record.Record) (any, error) {
	if text := record.Str(c, "sheet"); text != "" {
		w.imported(token, text)
	}
	w.execute(`UPDATE tank.events SET token_ids = $2 WHERE event_id = $1`, event,
		append([]string{}, record.Strings(c, "mentioned")...))
	if edges := record.List(c, "edges"); len(edges) > 0 {
		raw, err := record.Canonical(record.Record{"edges": edges})
		if err != nil {
			return nil, err
		}
		w.execute(`UPDATE tank.events SET beneficiaries = $2::jsonb WHERE event_id = $1`, event, raw)
	}
	if changed := record.Map(c, "settings"); changed != nil {
		bot, chat := "fake", opsChat
		if value, given := changed["telegram_token"]; given && value == nil {
			bot = ""
		}
		if value, given := changed["telegram_ops_chat"]; given && value == nil {
			chat = 0
		}
		w.Service = service(w.t, w.store, w.clock, bot, chat)
	}
	around := record.Map(c, "context")
	answer, err := w.ask(contracts.ToolCall{
		SessionID: record.Str(around, "session_id"), EventID: record.Str(around, "event_id"),
		Trigger: contracts.InputKind(record.Str(around, "trigger_kind")),
	}, record.Map(c, "arguments"))
	if err != nil {
		if n := w.count("telegram_messages"); n != 0 {
			w.t.Errorf("%d messages after a refusal", n)
		}
		return nil, err
	}
	sheets := int64(1)
	if record.Str(c, "sheet") != "" {
		sheets = 2
	}
	row := w.sheet(sheets)
	message, err := telegramdb.ByKey(testkit.Context(w.t), w.store, rows.TelegramKeySheet(row.SheetID))
	if err != nil {
		return nil, err
	}
	var content rows.SheetProposalContent
	if err := json.Unmarshal(message.Content, &content); err != nil {
		return nil, err
	}
	return record.Record{
		"result": answer, "caption": content.Caption,
		"row": record.Record{
			"token_id": row.TokenID, "event_id": *row.EventID, "session_id": *message.SessionID,
			"updated_markdown": row.Markdown, "reason": *row.Reason, "claim_ids": row.FactIDs,
		},
	}, nil
}

func TestParity_proposals(t *testing.T) {
	for _, c := range golden.Load(t, "testdata/golden/proposals.jsonl.gz") {
		t.Run(c.Name, func(t *testing.T) {
			given, err := record.Decode(c.Args)
			must(t, err)
			got, err := newWorld(t).replay(given.([]any)[0].(record.Record))
			if c.Error != nil {
				refusedWith(t, err, c.Error.Text)
				if kind := fault.KindOf(err); kind != c.Error.Type {
					t.Fatal(kind)
				}
				return
			}
			must(t, err)
			if problem := golden.Diff(c.Out, got, golden.CompareOptions{}); problem != "" {
				t.Fatal(problem)
			}
		})
	}
}

func TestAProposalWaitsForThePersonInTheOpsChat(t *testing.T) {
	w := newWorld(t)
	w.imported(token, oldText)
	id := w.proposed(newText, 0)
	row := w.sheet(id)
	if row.Status != rows.SheetProposed || row.Revision != nil || row.BaseRevision != 1 || row.DecidedAt != nil ||
		!row.CreatedAt.Equal(testkit.Now()) {
		t.Fatalf("%+v", row)
	}
	message, err := telegramdb.ByKey(testkit.Context(t), w.store, rows.TelegramKeySheet(id))
	must(t, err)
	if message.ChatID != opsChat || message.Kind != rows.TelegramSheetProposal || *message.SheetID != id ||
		*message.EventID != event {
		t.Fatalf("%+v", message)
	}
	if got := w.current(token).Markdown; got != oldText {
		t.Fatal(got)
	}
}

func TestAnOutcomeOfAMilestoneIsNotAClaim(t *testing.T) {
	w := newWorld(t)
	w.imported(token, oldText)
	args := arguments(newText)
	args["claim_ids"] = []any{reading + ".5"}
	want := "Every cited claim must be accepted and verified for this event"
	if _, err := w.ask(call(contracts.NewItem), args); err == nil || err.Error() != want {
		t.Fatal(err)
	}
}

func TestPort_test_automatic_edit_guard_holds_on_the_real_plain_text_documents(t *testing.T) {
	w := newWorld(t)
	old := seeded(t, "UNI")
	w.imported(token, old)
	lines := pytext.SplitLines(old)
	if slices.ContainsFunc(lines, func(line string) bool { return strings.HasPrefix(line, "#") }) {
		t.Fatal("the document has marks of headings")
	}
	longest := slices.MaxFunc(lines, func(a, b string) int { return pytext.Len(a) - pytext.Len(b) })
	with := func(text string) string { return strings.Replace(old, longest, text, 1) }
	edited := pytext.Slice(longest, 0, 500) + "REPLACED" + pytext.Slice(longest, 508, pytext.Len(longest))
	for _, refused := range []struct{ text, want string }{
		{with(edited) + "\r\nBrand new section\r\n" + strings.Repeat("Body.\r\n", 80), "sections"},
		{with(edited + "\r\n" + strings.Repeat("Appended.\r\n", 80)), "replace"},
		{with(longest + strings.Repeat(" extra", 400)), "at most"},
		{strings.Replace(old, "Executive summary", "Brand new section", 1), "sections"},
		{with("Brand new section"), "sections"},
	} {
		if _, err := w.ask(call(contracts.NewItem), arguments(refused.text)); err == nil || !strings.Contains(err.Error(), refused.want) {
			t.Fatalf("%v, want %s", err, refused.want)
		}
	}
	if w.current(token).Markdown != old {
		t.Fatal("the sheet has changed")
	}
	answer, err := w.ask(call(contracts.NewItem), arguments(with(edited)))
	must(t, err)
	want := record.Record{"status": "PENDING_HUMAN_APPROVAL", "token_id": token, "applied": false}
	if !record.Equal(answer, want) {
		t.Fatal(answer)
	}
}

func TestPort_test_proposal_too_long_for_the_ops_image_is_refused(t *testing.T) {
	w := newWorld(t)
	old := seeded(t, "UNI")
	w.imported(token, old)
	args := arguments(old)
	for i := range 60 {
		args["updated_markdown"] = record.Str(args, "updated_markdown") +
			"\r\nSection " + record.PyStr(int64(i)) + "\r\n" + strings.Repeat("x ", 400)
	}
	args["user_requested_expansion"] = true
	if _, err := w.ask(call(contracts.UserQuestion), args); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Fatal(err)
	}
	if n := w.count("token_sheets"); n != 1 {
		t.Fatal(n)
	}
}
