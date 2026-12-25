package marketdb_test

import (
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/marketdb"
)

func TestTheScriptKeeps30DaysOfPrintsAnd72HoursOfBooks(t *testing.T) {
	for _, rule := range []string{
		"toDateTime(toStartOfDay(ts)) + toIntervalHour(744))", "toDateTime(exchange_ts) + INTERVAL 72 HOUR",
	} {
		if !strings.Contains(marketdb.Retention(), rule) {
			t.Errorf("the script has no %q", rule)
		}
	}
}
