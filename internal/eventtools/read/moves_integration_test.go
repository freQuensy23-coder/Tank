//go:build integration

package read

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestTheMoveOfAPriceSinceAMoment(t *testing.T) {
	set, now := tools(t, noMarket{}), testkit.Now()
	p := &prices{answer: record.Record{"r_raw": -0.0564}}
	moves := NewMoves(set, p)
	percent, known, err := moves.Since(testkit.Context(t), "bitcoin:BTC", now.Add(-time.Hour), now)
	if err != nil || !known || percent > -5.63 || percent < -5.65 {
		t.Fatal(percent, known, err)
	}
	want := fmt.Sprintf("%d 2026-12-23T23:00:00Z 2026-12-23T23:58:00Z 2026-12-24T00:00:00Z limited", len(set.registry.spots("bitcoin:BTC")))
	if !slices.Equal(p.asked, []string{want}) {
		t.Fatal(p.asked)
	}
	for name, since := range map[string]time.Time{"unknown:TOKEN": now.Add(-time.Hour), "bitcoin:BTC": now.Add(-2 * time.Minute)} {
		if _, known, err := moves.Since(testkit.Context(t), name, since, now); known || err != nil {
			t.Error(name, known, err)
		}
	}
	p.answer = record.Record{"r_raw": nil}
	if _, known, err := moves.Since(testkit.Context(t), "bitcoin:BTC", now.Add(-time.Hour), now); known || err != nil {
		t.Fatal(known, err)
	}
	p.fail = errors.New("no answer")
	if _, _, err := moves.Since(testkit.Context(t), "bitcoin:BTC", now.Add(-time.Hour), now); !errors.Is(err, p.fail) {
		t.Fatal(err)
	}
}
