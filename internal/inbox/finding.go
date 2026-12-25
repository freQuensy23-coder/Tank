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
	{"what_happened", "WHAT HAPPENED, BOTH SIDES", true},
	{"size", "HOW BIG", true},
	{"mechanism", "HOW IT REACHES THE TOKEN", true},
	{"market", "WHAT THE MARKET KNEW AND DID", true},
	{"unknown", "STILL UNKNOWN", true},
	{"verdict", "VERDICT", true},
	{"not_verified", "NOT VERIFIED", true},
	{"watch_plan", "WATCH PLAN", true},
	{"more", "MORE", false},
}

func ReportText(report record.Record) (string, error) {
	lines := []string{"**" + reportTitle + "**"}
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
	return s.reply(ctx, tx, call, text, func(part int) string {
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
	return s.reply(ctx, tx, call, text, func(part int) string { return rows.TelegramKeyReport(call.EventID, part) })
}

func (s *Service) reply(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, text string, key func(part int) string,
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
	return len(parts), s.sayAs(ctx, tx, *card, parts, key)
}
