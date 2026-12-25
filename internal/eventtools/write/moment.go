package write

import (
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	staleGrade = "STALE"
	oldGrade   = "OLD"
)

type publicTime struct {
	at        *time.Time
	precision *rows.Precision
	basis     *string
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
	public := publicTime{at: stamp.Value, precision: &precision}
	if basis := pytext.Strip(record.Str(given, "basis")); basis != "" {
		public.basis = &basis
	}
	return public, nil
}

func freshness(public publicTime, seen time.Time, knownBefore bool) string {
	if knownBefore {
		return staleGrade
	}
	if public.at == nil {
		return "FRESH"
	}
	latest := *public.at
	switch *public.precision {
	case rows.PrecisionHour:
		latest = latest.Add(time.Hour)
	case rows.PrecisionDay:
		latest = latest.Add(24 * time.Hour)
	}
	switch age := seen.Sub(latest); {
	case age <= time.Hour:
		return "FRESH"
	case age <= 4*time.Hour:
		return "NORMAL"
	case age <= 8*time.Hour:
		return "MEDIUM"
	case age <= 24*time.Hour:
		return "POOR"
	}
	return oldGrade
}
