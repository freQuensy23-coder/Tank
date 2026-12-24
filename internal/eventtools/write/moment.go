package write

import (
	"regexp"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

var dateOnly = regexp.MustCompile(`^\d{4}-(\d{2}-\d{2}|W\d{2}(-\d)?)$|^\d{4}W\d{2}\d?$`)

type publicTime struct {
	at        *time.Time
	precision *rows.Precision
	basis     string
}

func readPublic(args record.Record) (publicTime, error) {
	stamp, err := timeprec.Propagate(args, "public_at", timeprec.PropagateOptions{})
	if err != nil {
		return publicTime{}, err
	}
	given := record.Map(args, "public_at")
	precision := rows.PrecisionUnknown
	switch declared := rows.Precision(record.Str(given, "precision")); declared {
	case rows.PrecisionExact, rows.PrecisionHour, rows.PrecisionDay:
		precision = declared
	}
	return publicTime{at: stamp.Value, precision: &precision, basis: record.Str(given, "basis")}, nil
}

func readEventTime(args record.Record) (*time.Time, error) {
	stamp, err := timeprec.Propagate(args, "event_time", timeprec.PropagateOptions{})
	if err != nil {
		return nil, err
	}
	if stamp.Precision != timeprec.Exact || dateOnly.MatchString(record.Str(record.Map(args, "event_time"), "value")) {
		return nil, nil
	}
	return stamp.Value, nil
}

func timingConfidence(args record.Record, precision rows.Precision) string {
	if given := record.Str(args, "timing_confidence"); given != "" {
		return given
	}
	switch precision {
	case rows.PrecisionExact:
		return "HIGH"
	case rows.PrecisionUnknown:
		return "LOW"
	}
	return "MEDIUM"
}

func basisText(basis string, checked []string, claims []rows.Fact, confidence string) *string {
	var lines []string
	if basis != "" {
		lines = append(lines, basis)
	}
	for _, source := range checked {
		lines = append(lines, "checked sources: "+source)
	}
	for _, claim := range claims {
		if !claim.Verified && claim.VerificationMissing != nil && *claim.VerificationMissing != "" {
			lines = append(lines, "failed checks: "+*claim.VerificationMissing)
		}
	}
	if confidence != "" {
		lines = append(lines, "timing confidence: "+confidence)
	}
	if len(lines) == 0 {
		return nil
	}
	return pointer(strings.Join(lines, "\n"))
}
