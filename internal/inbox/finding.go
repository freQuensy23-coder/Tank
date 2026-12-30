package inbox

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
	"github.com/freQuensy23-coder/Tank/internal/tgformat"
)

const (
	noCardText = "%s replies to the first delivered card of the event; " +
		"no card of this event has been delivered to Telegram yet"
	noFindingText  = "post_finding needs a text the reader can see"
	reportSentText = "The research report of this event has already been published; a second publish_research " +
		"replaces nothing. A new fact that changes the verdict or the recommendation goes with post_finding"
	noReportText = "publish_research needs a visible answer in %s"
	lowLevelText = "The level of this event is LOW and the reader knows it: it is not important enough for another message in Tank Alerts. " +
		"End the turn without sending anything; a new fact that raises the level goes to report_event"
	longFindingText = "A finding is one short message of at most %d characters; this one has %d. Send only the new fact, " +
		"its numbers, its source and what it changes"
	droppedText    = "**LEVEL: was %s, now %s**\n\n%s"
	fullReportText = "TANK OPS · Полный отчёт исследования\nСобытие: %s\nУровень: %s"

	reportTitle = "DEEP RESEARCH"

	findingLimit = 1200
)

type reportSection struct {
	field, title      string
	required, decides bool
}

var reportSections = []reportSection{
	{"card_was_wrong", "WHAT THE FIRST CARD GOT WRONG", false, true},
	{"verdict", "VERDICT", true, true},
	{"recommendation", "WHAT I WOULD DO", true, true},
	{"what_happened", "WHAT HAPPENED, BOTH SIDES", true, false},
	{"size", "HOW BIG", true, false},
	{"mechanism", "HOW IT REACHES THE TOKEN", true, false},
	{"who_else", "WHO ELSE WINS OR LOSES", true, false},
	{"market", "WHAT THE MARKET KNEW AND DID", true, false},
	{"unknown", "STILL UNKNOWN", true, false},
	{"not_verified", "NOT VERIFIED", true, false},
	{"watch_plan", "WATCH PLAN", true, false},
	{"more", "MORE", false, false},
}

func levelLine(report record.Record) (string, error) {
	level, before := record.Str(report, "class"), record.Str(report, "class_before")
	reason := pytext.Strip(store.CleanText(record.Str(report, "class_reason")))
	if level == "" || !tgformat.Visible(reason) {
		return "", fault.Value(noReportText, "class_reason")
	}
	if before != "" && before != level {
		level = "was " + before + ", now " + level
	}
	return "**LEVEL: " + level + "**\n" + reason, nil
}

func ReportText(report record.Record) (full, short string, err error) {
	level, err := levelLine(report)
	if err != nil {
		return "", "", err
	}
	lines := []string{"**" + reportTitle + "**", level}
	brief := slices.Clone(lines)
	low := rows.ClassNamed(record.Str(report, "class")) == rows.ClassLow
	for _, section := range reportSections {
		answer := pytext.Strip(store.CleanText(record.Str(report, section.field)))
		switch {
		case tgformat.Visible(answer):
			written := "**" + section.title + "**\n" + answer
			lines = append(lines, written)
			if section.decides && (!low || section.field == "card_was_wrong") {
				brief = append(brief, written)
			}
		case section.required:
			return "", "", fault.Value(noReportText, section.field)
		}
	}
	return strings.Join(lines, "\n\n"), strings.Join(brief, "\n\n"), nil
}

func (s *Service) Finding(ctx context.Context, tx store.Tx, call contracts.ToolCall, text string) (int, error) {
	if !tgformat.Visible(store.CleanText(text)) {
		return 0, fault.Value(noFindingText)
	}
	if length := pytext.Len(text); length > findingLimit {
		return 0, fault.Value(longFindingText, findingLimit, length)
	}
	event, err := eventsdb.Get(ctx, tx, call.EventID)
	if err != nil {
		return 0, err
	}
	var class rows.EventClass
	if event != nil && event.Class != nil && *event.Class == rows.ClassLow {
		told, err := telegramdb.ToldClass(ctx, tx, call.EventID)
		if err != nil {
			return 0, err
		}
		if told == rows.ClassLow {
			return 0, fault.Value(lowLevelText)
		}
		class = rows.ClassLow
		text = fmt.Sprintf(droppedText, told.Name(), class.Name(), text)
	}
	return s.reply(ctx, tx, call, text, class, func(part int) string {
		return rows.TelegramKeyFinding(call.SessionID, call.CallID, part)
	})
}

func (s *Service) Report(ctx context.Context, tx store.Tx, call contracts.ToolCall, report record.Record) (int, error) {
	full, short, err := ReportText(report)
	if err != nil {
		return 0, err
	}
	sent, err := telegramdb.ByKey(ctx, tx, rows.TelegramKeyReport(call.EventID, 0))
	if err != nil {
		return 0, err
	}
	if sent != nil {
		return 0, fault.Value(reportSentText)
	}
	class := rows.ClassNamed(record.Str(report, "class"))
	parts, err := s.reply(ctx, tx, call, short, class, func(part int) string { return rows.TelegramKeyReport(call.EventID, part) })
	if err != nil || s.OpsChat == 0 {
		return parts, err
	}
	full = store.CleanText(full)
	_, _, err = s.Outbox.Enqueue(ctx, tx, contracts.OutMessage{
		Kind: rows.TelegramNotice, ChatID: s.OpsChat, Key: rows.TelegramKeyFullReport(call.EventID),
		EventID: call.EventID, SessionID: call.SessionID,
		Content: rows.NoticeContent{
			Text: fmt.Sprintf(fullReportText, call.EventID, class), Document: &full, Filename: "research-" + call.EventID + ".txt",
		},
	})
	return parts, err
}

func (s *Service) reply(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, text string, class rows.EventClass,
	key func(part int) string,
) (int, error) {
	card, err := telegramdb.ThreadCard(ctx, tx, call.EventID)
	if err != nil {
		return 0, err
	}
	if card == nil {
		return 0, fault.Value(noCardText, call.Tool)
	}
	card.EventID, card.SessionID, card.ItemID = &call.EventID, &call.SessionID, nil
	parts := answerParts(text, true)
	return len(parts), s.sayAs(ctx, tx, *card, class, parts, key)
}
