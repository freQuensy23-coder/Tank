//go:build integration

package timer

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func (f *fixture) priced(id, eventID string, percent float64, due time.Time) {
	f.Helper()
	token := "bitcoin:BTC"
	must(f, f.env.Store.InTx(testkit.Context(f), func(ctx context.Context, tx store.Tx) error {
		return eventsdb.AddMilestone(ctx, tx, rows.Milestone{
			MilestoneID: id, EventID: eventID, Text: "name of " + id, TokenID: &token, MovePercent: &percent, DueAt: due,
			Status: rows.MilestoneArmed, CreatedAt: noon,
		})
	}))
}

func TestAPriceBringsTheStoryBackOnce(t *testing.T) {
	f := newFixture(t)
	f.event("story", noon)
	f.priced("fall", "story", -5, noon.Add(day))
	f.priced("rise", "story", 5, noon.Add(day))
	f.market.percent = -4.9
	f.ok(noon.Add(10 * time.Minute))
	f.messages()
	f.market.percent = -5.64
	f.ok(noon.Add(11 * time.Minute))
	f.ok(noon.Add(12 * time.Minute))
	f.messages("milestone:fall")
	f.milestones("fall FIRED, rise ARMED")
	var got rows.MilestonePayload
	must(t, json.Unmarshal(f.sent()[0].Payload, &got))
	if got.Text != "name of fall" || got.TokenID != "bitcoin:BTC" || got.Moved == nil || *got.Moved != -5.6 {
		t.Fatalf("%+v", got)
	}
	if !slices.Contains(f.market.asked, "bitcoin:BTC 12:00 12:11") {
		t.Fatal(f.market.asked)
	}
	f.market.percent = 5
	f.ok(noon.Add(13 * time.Minute))
	f.messages("milestone:fall", "milestone:rise")
	f.ok(noon.Add(day))
	f.messages("milestone:fall", "milestone:rise")
}

func TestAPriceThatDoesNotMoveComesBackAtItsDate(t *testing.T) {
	f := newFixture(t)
	f.event("story", noon)
	f.priced("fall", "story", -5, noon.Add(time.Hour))
	f.ok(noon.Add(time.Hour))
	f.messages("milestone:fall")
	if strings.Contains(string(f.sent()[0].Payload), "moved_percent") {
		t.Fatal(string(f.sent()[0].Payload))
	}
}

func TestWithoutAPriceTheDateGoesOnWaiting(t *testing.T) {
	f := newFixture(t)
	f.event("story", noon)
	f.priced("fall", "story", -5, noon.Add(time.Hour))
	f.milestone("vote", "story", noon.Add(20*time.Minute))
	f.market = market{percent: -50, unknown: true}
	f.ok(noon.Add(10 * time.Minute))
	f.messages()
	f.market = market{percent: -50, fail: errors.New("no market")}
	if err := f.tick(noon.Add(20 * time.Minute)); err == nil {
		t.Fatal("a market that fails is not reported")
	}
	f.messages("milestone:vote")
	f.milestones("fall ARMED, vote FIRED")
	f.market = market{percent: -50}
	f.ok(noon.Add(21 * time.Minute))
	f.messages("milestone:vote", "milestone:fall")
}

func TestOnePriceThatFailsDoesNotHoldTheOthers(t *testing.T) {
	f := newFixture(t)
	f.event("story", noon)
	f.priced("first", "story", -5, noon.Add(day))
	f.priced("second", "story", -5, noon.Add(day))
	f.market = market{percent: -4.999999999999998, fail: errors.New("no market")}
	if err := f.tick(noon.Add(10 * time.Minute)); err == nil {
		t.Fatal("a market that fails is not reported")
	}
	if got := f.sent(); len(got) != 1 {
		t.Fatalf("%d messages after one failure of two", len(got))
	}
	f.ok(noon.Add(11 * time.Minute))
	f.milestones("first FIRED, second FIRED")
}
