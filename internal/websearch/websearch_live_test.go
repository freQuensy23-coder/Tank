//go:build live

package websearch

import (
	"context"
	"os"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/clock"
)

func TestLiveSearchReturnsResults(t *testing.T) {
	timer := clock.System{}
	s, err := New(Deps{Gen: generation(t, os.Getenv("TANK_FIRECRAWL_API_KEY")), Clock: timer, Limiter: limiter(t, timer)})
	if err != nil {
		t.Fatal(err)
	}
	var attempts journal
	results, err := s.Search(context.Background(), "ethereum foundation blog", attempts.add)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) == 0 || results[0].URL == "" || len(attempts.list) == 0 {
		t.Fatalf("%d results after %d attempts", len(results), len(attempts.list))
	}
}
