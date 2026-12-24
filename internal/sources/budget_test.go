package sources

import (
	"net/http"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/ratebudget"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func spent(t *testing.T, s *Service, times int, r request) time.Duration {
	t.Helper()
	before := s.Clock.Now()
	for range times {
		if err := s.limits.acquire(t.Context(), r); err != nil {
			t.Fatal(err)
		}
	}
	return s.Clock.Now().Sub(before)
}

func warm(t *testing.T) *Service {
	t.Helper()
	clock := testkit.Clock()
	s := offline(t, testkit.Generation(t), refuse)
	s.Clock = clock
	s.limits.budgets = ratebudget.New(clock)
	clock.Advance(10 * time.Minute)
	return s
}

func TestPort_sec_provider_and_source_configured_budgets_are_shared(t *testing.T) {
	s := warm(t)
	news, filings := request{url: "https://www.sec.gov/news/x.rss"}, request{url: "https://data.sec.gov/x"}
	if spent(t, s, 3, news)+spent(t, s, 2, filings) != 0 {
		t.Error("five requests fit into one second")
	}
	if spent(t, s, 1, filings) == 0 {
		t.Error("the sixth request to any host of the SEC waits")
	}
	limited := request{url: "https://www.sec.gov/cgi-bin/browse-edgar", limits: []float64{25}}
	if waited := spent(t, s, 26, limited); waited < 50*time.Second {
		t.Error(waited)
	}
}

func TestPort_binance_source_discovery_leaves_shared_market_weights_to_capture(t *testing.T) {
	s := warm(t)
	for _, url := range []string{
		"https://api.binance.com/api/v3/exchangeInfo", "https://fapi.binance.com/fapi/v1/exchangeInfo",
		"https://api.binance.com/unconfigured-api-path",
	} {
		if waited := spent(t, s, 2000, request{method: http.MethodGet, url: url, weight: 100}); waited != 0 {
			t.Error(url, waited)
		}
	}
}
