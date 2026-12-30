package write

import (
	"context"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

const (
	researchSchema = "skills/tank-event-analyst/publish_research.schema.json"
	cutText        = "These texts arrived at their maximum length, so they stopped in the middle; Tank left out the " +
		"unfinished last sentence. Send nothing for it, unless a lost fact changes the verdict or the recommendation: then post_finding."
)

var (
	sentenceEnd   = regexp.MustCompile("[^\\d\\s][.!?…][)\\]\"'»*_`]*\\s*$")
	sentenceBreak = regexp.MustCompile("\\S[.!?…][)\\]\"'»*_`]*\\s")
	listNumber    = regexp.MustCompile(`(?:^|\n)\s*\d+[.]\s$`)
)

func (s *Set) publishResearch(
	ctx context.Context, tx store.Tx, call contracts.ToolCall, args record.Record, _ any,
) (any, error) {
	event, err := eventsdb.Get(ctx, tx, call.EventID)
	if err != nil {
		return nil, err
	}
	if event == nil {
		return nil, eventsdb.ErrNotFound
	}
	before, err := s.Cards.ShownClass(ctx, tx, call.EventID)
	if err != nil {
		return nil, err
	}
	if before == nil {
		before = event.Class
	}
	args["class_before"] = levelName(before)
	cut := s.withoutBrokenEnds(args)
	parts, err := s.Sessions.PublishReport(ctx, tx, call, args)
	if err != nil {
		return nil, err
	}
	if event.Lifecycle != rows.LifecycleMerged {
		now := s.Clock.Now()
		saved, feeds := s.graded(*event, rows.ClassNamed(record.Str(args, "class")), now)
		if err := eventsdb.Save(ctx, tx, saved); err != nil {
			return nil, err
		}
		if len(feeds) > 0 {
			if err := newsdb.RaiseFast(ctx, tx, feeds, now.Add(fastWindow)); err != nil {
				return nil, err
			}
		}
	}
	shown := record.Record{"published": true, "parts": int64(parts), "delivery_status": "QUEUED"}
	if len(cut) > 0 {
		shown["cut_fields"], shown["explanation"] = cut, cutText
	}
	return shown, s.OpsCards.Event(ctx, tx, call.EventID)
}

func reportCaps(gen *config.Generation) (map[string]int, error) {
	schema, err := gen.JSON(researchSchema)
	if err != nil {
		return nil, err
	}
	fields, _ := schema.(record.Record)
	caps := map[string]int{}
	for name, field := range record.Map(fields, "properties") {
		described, _ := field.(record.Record)
		if most, given := record.Float(described, "maxLength"); given {
			caps[name] = int(most)
		}
	}
	return caps, nil
}

func (s *Set) withoutBrokenEnds(report record.Record) (cut []any) {
	for _, field := range slices.Sorted(maps.Keys(s.caps)) {
		text := record.Str(report, field)
		if pytext.Len(text) < s.caps[field] || sentenceEnd.MatchString(text) {
			continue
		}
		report[field] = finished(text)
		cut = append(cut, field)
	}
	return cut
}

func finished(text string) string {
	end := strings.LastIndexByte(text, '\n')
	for _, found := range slices.Backward(sentenceBreak.FindAllStringIndex(text, -1)) {
		if !listNumber.MatchString(text[:found[1]]) {
			end = max(end, found[1])
			break
		}
	}
	if end < len(text)/2 {
		return text + "…"
	}
	return pytext.RStrip(text[:end])
}
