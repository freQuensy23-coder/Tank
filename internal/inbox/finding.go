package inbox

import (
	"context"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
	"github.com/freQuensy23-coder/Tank/internal/tgformat"
)

const (
	noCardText = "%s replies to the first delivered card of the event; " +
		"no card of this event has been delivered to Telegram yet"
	noFindingText  = "post_finding needs a text the reader can see"
	reportSentText = "The research report of this event has already been published; a second publish_research " +
		"replaces nothing. Send an important addition with post_finding"
	noReportText = "publish_research needs a visible answer in %s"

	reportTitle = "DEEP RESEARCH"
)

type reportSection struct {
	field, title string
	required     bool
}

var reportSections = []reportSection{
	{"card_was_wrong", "WHAT THE FIRST CARD GOT WRONG", false},
	{"verdict", "VERDICT", true},
	{"recommendation", "WHAT I WOULD DO", true},
	{"what_happened", "WHAT HAPPENED, BOTH SIDES", true},
	{"size", "HOW BIG", true},
	{"mechanism", "HOW IT REACHES THE TOKEN", true},
	{"who_else", "WHO ELSE WINS OR LOSES", true},
	{"market", "WHAT THE MARKET KNEW AND DID", true},
	{"unknown", "STILL UNKNOWN", true},
	{"not_verified", "NOT VERIFIED", true},
	{"watch_plan", "WATCH PLAN", true},
	{"more", "MORE", false},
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

func ReportText(report record.Record) (string, error) {
	level, err := levelLine(report)
	if err != nil {
		return "", err
	}
	lines := []string{"**" + reportTitle + "**", level}
	for _, section := range reportSections {
		answer := pytext.Strip(store.CleanText(record.Str(report, section.field)))
		switch {
		case tgformat.Visible(answer):
			lines = append(lines, "**"+section.title+"**\n"+answer)
		case section.required:
			return "", fault.Value(noReportText, section.field)
		}
	}
	return strings.Join(lines, "\n\n"), nil
}

func (s *Service) Finding(ctx context.Context, tx store.Tx, call contracts.ToolCall, text string) (int, error) {
	if !tgformat.Visible(store.CleanText(text)) {
		return 0, fault.Value(noFindingText)
	}
	return s.reply(ctx, tx, call, text, "", func(part int) string {
		return rows.TelegramKeyFinding(call.SessionID, call.CallID, part)
	})
}

func (s *Service) Report(ctx context.Context, tx store.Tx, call contracts.ToolCall, report record.Record) (int, error) {
	text, err := ReportText(report)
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
	return s.reply(ctx, tx, call, text, class, func(part int) string { return rows.TelegramKeyReport(call.EventID, part) })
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
