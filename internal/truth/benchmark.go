package truth

import (
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/truth/model"
	"github.com/freQuensy23-coder/Tank/internal/truth/render"
)

type benchmarkReaction struct {
	RawReturn     *float64   `json:"r_raw"`
	RawReason     *string    `json:"r_raw_reason"`
	Method        string     `json:"r_raw_method"`
	Venue         *string    `json:"r_raw_venue"`
	PriceStart    *model.Dec `json:"price_start"`
	StartAt       *time.Time `json:"price_start_observed_at"`
	PriceEnd      *model.Dec `json:"price_end"`
	EndAt         *time.Time `json:"price_end_observed_at"`
	NotApplicable []string   `json:"not_applicable"`
	Reason        string     `json:"reason"`
}

func benchmarkDocument(r model.BenchmarkReaction) (record.Record, error) {
	reaction := benchmarkReaction{
		RawReturn: r.RawReturn, Method: "BASE_KLINE_CLOSE_LARGEST_SPOT_VENUE", Venue: r.Venue,
		PriceStart: r.PriceStart, StartAt: r.PriceStartObservedAt, PriceEnd: r.PriceEnd, EndAt: r.PriceEndObservedAt,
		NotApplicable: []string{"r_btc_adj", "pctile", "spot_cvd", "oi", "funding", "liquidations"}, Reason: "NOT_APPLICABLE",
	}
	if r.RawReturn == nil {
		reaction.RawReason = model.Ptr(model.Incomplete)
	}
	document, err := render.Plain(reaction)
	if err != nil {
		return nil, err
	}
	return document.(record.Record), nil
}
