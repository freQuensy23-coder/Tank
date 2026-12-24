package marketdb_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/marketdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestTheScriptKeepsWhatTheConfigurationSays(t *testing.T) {
	gen := testkit.Generation(t)
	days, hours := gen.ThresholdInt("trades_retention_days", 0), gen.ThresholdInt("book_summary_retention_hours", 0)
	for _, rule := range []string{
		fmt.Sprintf("toDateTime(toStartOfDay(ts)) + toIntervalHour(%d))", (days+1)*24),
		fmt.Sprintf("toDateTime(exchange_ts) + INTERVAL %d HOUR", hours),
	} {
		if !strings.Contains(marketdb.Retention(), rule) {
			t.Errorf("config/thresholds.yaml asks for %d days of trades and %d hours of books, but the script has no %q", days, hours, rule)
		}
	}
}
