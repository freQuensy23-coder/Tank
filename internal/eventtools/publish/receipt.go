package publish

import (
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/record"
)

func disposition(published bool, reason string) string {
	switch {
	case published:
		return "PUBLISHED"
	case slices.Contains([]string{
		"TERMINAL_EVENT", "FIRST_CARD_ALREADY_GENERATED", "BELOW_MAJOR", "LOW_CERTAINTY", "STALE", "INVALIDATED",
		noChange, "STALE_STATE_CHANGE",
	}, reason):
		return "SUPPRESSED"
	}
	return "REFUSED"
}

func (s *Set) report(eventID string, args, result record.Record) {
	published, _ := record.Bool(result, "published")
	reason := record.Str(result, "reason")
	s.Log.Info("Card publication decided", "event_id", eventID, "kind", record.Str(args, "kind"),
		"disposition", disposition(published, reason), "reason", reason, "version", result["version"])
}
