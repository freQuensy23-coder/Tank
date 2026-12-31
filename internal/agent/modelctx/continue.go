package modelctx

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

const (
	defaultResearchMinutes = 30
	defaultDecisionMinutes = 5

	newItemText   = "Research this article and end with one call of decide. Time: until {ends_at} UTC."
	itemAddedText = "A new article of this story. Decide about what is new in it. Time: until {ends_at} UTC."
	milestoneText = `The date "{text}" has come. Find out what happened, then decide. Time: until {ends_at} UTC.`
	priceText     = `The price moved {moved}% since you named "{text}". Find out why: see everything that came out since ` +
		`then, also outside this story. Then decide. Time: until {ends_at} UTC.`

	interruptedText = "Your work on this news was interrupted by a question of the reader, which is answered now. " +
		"Go on where you stopped. Time: until {ends_at} UTC."
	noDecisionText = "Your last turn ended without decide, so nothing is recorded about this news. " +
		"Go on and call decide. Time: until {ends_at} UTC."
	timeLimitText = "The time for research is over. Call decide now with what you know. " +
		"What you could not confirm is a no. This turn ends at {ends_at} UTC."
)

type Limits struct {
	Research, Decision time.Duration
}

func ReadLimits(gen *config.Generation) Limits {
	minutes := func(name string, fallback float64) time.Duration {
		return time.Duration(gen.ThresholdFloat(name, fallback) * float64(time.Minute))
	}
	return Limits{
		Research: minutes("research_limit_min", defaultResearchMinutes),
		Decision: minutes("decision_turn_min", defaultDecisionMinutes),
	}
}

func (l Limits) Left(news rows.ContinuePayload) time.Duration {
	left := l.Research - time.Duration(news.SpentSeconds*float64(time.Second))
	if len(news.Used) > 0 {
		return max(left, l.Decision)
	}
	return left
}

func EndsAt(at time.Time) string { return at.UTC().Format("2006-01-02 15:04") }

func instruction(kind contracts.InputKind, why string, message record.Record, endsAt time.Time) (string, error) {
	text, known := map[contracts.InputKind]string{
		contracts.NewItem: newItemText, contracts.ItemAdded: itemAddedText, contracts.Milestone: milestoneText,
	}[kind]
	moved, priced := record.Float(message, "moved_percent")
	if priced && kind == contracts.Milestone {
		text = priceText
	}
	if kind == contracts.Continue {
		text, known = map[string]string{
			contracts.WhyInterrupted: interruptedText, contracts.WhyNoDecision: noDecisionText,
			contracts.WhyTimeLimit: timeLimitText,
		}[why]
	}
	if !known {
		return "", fault.Value("An input of kind %s has no text of this kind", kind)
	}
	return strings.NewReplacer(
		"{text}", pytext.CollapseSpace(record.Str(message, "text")), "{ends_at}", EndsAt(endsAt),
		"{moved}", strconv.FormatFloat(moved, 'f', 1, 64),
	).Replace(text), nil
}

func milestoneOf(all []rows.Milestone, id string) *rows.Milestone {
	at := slices.IndexFunc(all, func(m rows.Milestone) bool { return m.MilestoneID == id })
	if at < 0 {
		return nil
	}
	return &all[at]
}
