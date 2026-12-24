package quality

import (
	"slices"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
)

const (
	notEstimable = "NOT_ESTIMABLE"

	streamWatermark = "STREAM_WATERMARK"
	lastEvent       = "LAST_EVENT"
)

type Stream struct {
	Basis          string  `json:"freshness_basis"`
	CoverageStatus any     `json:"coverage_status"`
	Detail         *string `json:"detail"`
}

type FieldAge struct {
	Collection   string             `json:"collection"`
	InstrumentID any                `json:"instrument_id"`
	MetricKey    any                `json:"metric_key"`
	Kind         any                `json:"kind"`
	Chain        any                `json:"chain"`
	ObservedAt   timeprec.Timestamp `json:"observed_at"`
	CadenceS     *float64           `json:"cadence_s"`
	Source       string             `json:"cadence_source"`
	AgeS         float64            `json:"age_s"`
	Reason       *string            `json:"reason"`
	*Stream
}

type Check struct {
	FieldAge
	Fresh bool `json:"fresh"`
}

type observation struct {
	key       [4]any
	series    Series
	at        time.Time
	observed  timeprec.Timestamp
	intervalH *float64
}

func textOf(v any) string {
	if v == nil {
		return ""
	}
	return record.PyStr(v)
}

func nullable(text string) any {
	if text == "" {
		return nil
	}
	return text
}

func byKey(a, b observation) int {
	for i := range a.key {
		if order := strings.Compare(textOf(a.key[i]), textOf(b.key[i])); order != 0 {
			return order
		}
	}
	return 0
}

func Freshness(s model.Snapshot, series model.SeriesEvidence, end time.Time) ([]Check, error) {
	checks := []Check{}
	for _, collection := range [...]string{
		model.SeriesFlowBars, model.SeriesKlines, model.SeriesBooks, model.SeriesOI, model.SeriesFunding,
		model.SeriesLiquidations, model.SeriesTickers, seriesSupply,
	} {
		found := marketObservations(series, collection)
		if collection == seriesSupply {
			var err error
			if found, err = supplyObservations(s, end); err != nil {
				return nil, err
			}
		}
		slices.SortStableFunc(found, byKey)
		for _, o := range found {
			check, err := fieldCheck(s, collection, o, end)
			if err != nil {
				return nil, err
			}
			checks = append(checks, check)
		}
	}
	return checks, nil
}

func seriesOf(r model.SeriesHealth) Series { return Series{r.InstrumentID, r.MetricKey, r.Kind} }

func marketObservations(series model.SeriesEvidence, collection string) []observation {
	var found []observation
	for _, r := range series.HealthOf(collection, "") {
		if r.LastAt == nil {
			continue
		}
		o := observation{
			key:    [4]any{nullable(r.InstrumentID), nullable(r.MetricKey), nullable(r.Kind), nil},
			series: seriesOf(r), at: *r.LastAt, observed: r.LastStamp(), intervalH: r.LastInterval,
		}
		if r.IsBar() {
			o.observed.Anchor = timeprec.AnchorUnspecified
			o.observed, o.at = o.observed.Offset(time.Minute), o.at.Add(time.Minute)
		}
		found = append(found, o)
	}
	return found
}

func supplyObservations(s model.Snapshot, end time.Time) ([]observation, error) {
	owners := map[string]string{}
	for _, i := range s.Instruments {
		owners[i.InstrumentID] = i.TokenID
	}
	var found []observation
	for _, row := range s.Supply {
		if owner, present := row["token_id"]; present && !record.Equal(owner, s.TokenID) {
			continue
		} else if known := owners[record.Str(row, "instrument_id")]; !present && known != "" && known != s.TokenID {
			continue
		}
		if row["available"] == false {
			continue
		}
		at, field, err := model.RowTime(row)
		if err != nil {
			return nil, err
		}
		if at == nil || at.After(end) {
			continue
		}
		stamp, err := timeprec.Propagate(row, field, timeprec.PropagateOptions{PrecisionAliases: []string{"timestamp_precision", "precision"}})
		if err != nil {
			return nil, err
		}
		o := observation{
			key:    [4]any{plain(row["instrument_id"]), plain(row["metric_key"]), plain(kindOf(row)), plain(row["chain"])},
			series: Series{record.Str(row, "instrument_id"), record.Str(row, "metric_key"), kindText(row)}, at: *at, observed: stamp,
		}
		same := slices.IndexFunc(found, func(other observation) bool { return record.Equal(other.key[:], o.key[:]) })
		switch {
		case same < 0:
			found = append(found, o)
		case o.at.After(found[same].at):
			found[same] = o
		}
	}
	return found, nil
}

func fieldCheck(s model.Snapshot, collection string, o observation, end time.Time) (Check, error) {
	cadence := CaptureCadence(s, collection, o.series)
	at := o.at
	var stream *Stream
	switch {
	case isBar(collection):
		mark, err := observedThrough(s, collection, o.series.InstrumentID)
		if err != nil {
			return Check{}, err
		}
		if mark != nil && at.Before(*mark) && !mark.After(end) {
			at = *mark
		}
	case collection == model.SeriesFunding && o.series.Kind == model.FundingSettled && o.intervalH != nil && *o.intervalH != 0:
		cadence = Cadence{model.Ptr(*o.intervalH * 3600), "SETTLEMENT_INTERVAL"}
	case collection == model.SeriesLiquidations:
		stream = &Stream{Basis: lastEvent}
		stream.CoverageStatus = plain(record.Map(entryMap(s, collection), "coverage_status_by_instrument")[o.series.InstrumentID])
		if mark := watermarkOf(s, collection, o.series.InstrumentID); mark != nil {
			seen, err := timeprec.ParseTime(mark)
			if err != nil {
				return Check{}, err
			}
			at, stream.Basis = seen, streamWatermark
		}
	}
	observed := o.observed
	if !at.Equal(o.at) {
		observed = timeprec.Timestamp{Value: &at, Reason: model.Incomplete}
	}
	age := model.Seconds(end.Sub(at))
	if !isBar(collection) {
		if published := sourceInterval(s, o.series, o.at); published != nil {
			cadence = Cadence{&published.allowedS, "SOURCE_INTERVAL_PLUS_PUBLISH_LAG"}
			age = model.Seconds(end.Sub(published.start))
		}
	}
	check := Check{
		FieldAge: FieldAge{
			Collection: collection, InstrumentID: o.key[0], MetricKey: o.key[1], Kind: o.key[2], Chain: o.key[3],
			ObservedAt: observed, CadenceS: cadence.Seconds, Source: cadence.Source, AgeS: age, Stream: stream,
		},
		Fresh: cadence.Seconds != nil && 0 <= age && age <= *cadence.Seconds,
	}
	switch {
	case check.Fresh:
	case cadence.Seconds == nil:
		check.Reason = model.Ptr(notEstimable)
	default:
		check.Reason = model.Ptr(model.Incomplete)
	}
	if stream != nil && !check.Fresh && stream.Basis != streamWatermark {
		stream.Detail = model.Ptr("STREAM_CONNECTION_UNPROVEN")
	}
	return check, nil
}
