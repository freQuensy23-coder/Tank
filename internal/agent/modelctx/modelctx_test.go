package modelctx

import (
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestTheLastLineOfEveryMessage(t *testing.T) {
	endsAt := time.Date(2026, 12, 24, 2, 47, 59, 0, time.FixedZone("", 2*60*60))
	for _, c := range []struct {
		kind contracts.InputKind
		why  string
		want string
	}{
		{contracts.NewItem, "", "Research this article and end with one call of decide. Time: until 2026-12-24 00:47 UTC."},
		{contracts.ItemAdded, "", "A new article of this story. Decide about what is new in it. Time: until 2026-12-24 00:47 UTC."},
		{contracts.Milestone, "", `The date "Vote {ends_at} ends" has come. Find out what happened, then decide. Time: until 2026-12-24 00:47 UTC.`},
		{contracts.Continue, contracts.WhyInterrupted, "Your work on this news was interrupted by a question of the reader, which is answered now. " +
			"Go on where you stopped. Time: until 2026-12-24 00:47 UTC."},
		{contracts.Continue, contracts.WhyNoDecision, "Your last turn ended without decide, so nothing is recorded about this news. " +
			"Go on and call decide. Time: until 2026-12-24 00:47 UTC."},
		{contracts.Continue, contracts.WhyTimeLimit, "The time for research is over. Call decide now with what you know. " +
			"What you could not confirm is a no. This turn ends at 2026-12-24 00:47 UTC."},
	} {
		got, err := instruction(c.kind, c.why, record.Record{"text": "Vote\n {ends_at} ends"}, endsAt)
		if err != nil || got != c.want {
			t.Errorf("%s %s\ngot  %s, %v\nwant %s", c.kind, c.why, got, err, c.want)
		}
	}
	for _, kind := range []contracts.InputKind{contracts.UserQuestion, contracts.Continue, "OTHER"} {
		if text, err := instruction(kind, "", nil, endsAt); err == nil {
			t.Errorf("%s has the text %q", kind, text)
		}
	}
	got, err := instruction(contracts.Milestone, "", record.Record{"text": "Holders sell", "moved_percent": -5.6}, endsAt)
	want := `The price moved -5.6% since you named "Holders sell". Find out why: see everything that came out since then, ` +
		`also outside this story. Then decide. Time: until 2026-12-24 00:47 UTC.`
	if err != nil || got != want {
		t.Errorf("got  %s, %v\nwant %s", got, err, want)
	}
}

func TestTheTimeThatIsLeft(t *testing.T) {
	limits := ReadLimits(testkit.Generation(t))
	if limits != (Limits{Research: 30 * time.Minute, Decision: 5 * time.Minute}) {
		t.Fatal(limits)
	}
	for _, c := range []struct {
		spent float64
		used  []string
		want  time.Duration
	}{
		{0, nil, 30 * time.Minute},
		{600, nil, 20 * time.Minute},
		{1900, nil, -100 * time.Second},
		{600, []string{contracts.WhyNoDecision}, 20 * time.Minute},
		{1700, []string{contracts.WhyNoDecision}, 5 * time.Minute},
		{1800, []string{contracts.WhyTimeLimit}, 5 * time.Minute},
	} {
		if got := limits.Left(rows.ContinuePayload{SpentSeconds: c.spent, Used: c.used}); got != c.want {
			t.Errorf("%v %v leaves %s, want %s", c.spent, c.used, got, c.want)
		}
	}
}
