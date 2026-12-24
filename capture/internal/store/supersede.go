package store

import (
	"github.com/freQuensy23-coder/Tank/capture/internal/flow"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
)

func supersede(stored, row marketdata.Row) (marketdata.Row, bool) {
	switch next := row.(type) {
	case marketdata.FlowBar:
		if known, ok := stored.(marketdata.FlowBar); ok {
			return flow.Supersede(known, next)
		}
	case marketdata.Kline:
		if known, ok := stored.(marketdata.Kline); ok {
			if known.Complete && !next.Complete {
				return stored, false
			}
			row = keepRate(known, next)
		}
	case marketdata.Book:
		if known, ok := stored.(marketdata.Book); ok && next.IndependentREST == nil {
			confirmed := next
			confirmed.SecondPathConfirmed, confirmed.IndependentREST = known.SecondPathConfirmed, known.IndependentREST
			if confirmed.SameFacts(known) {
				return stored, false
			}
		}
	case marketdata.Reading:
		if known, ok := stored.(marketdata.Reading); ok {
			row = keepValue(known, next)
		}
	case marketdata.Liquidation:
		if known, ok := stored.(marketdata.Liquidation); ok && known.NotionalUSD != nil {
			next.NotionalUSD = known.NotionalUSD
			row = next
		}
	}
	return row, !row.SameFacts(stored)
}

func either(known, next *pydec.Dec) *pydec.Dec {
	if next == nil {
		return known
	}
	return next
}

func keepRate(known, next marketdata.Kline) marketdata.Kline {
	kept := next
	kept.VolumeUSD, kept.QuoteUSDRate = known.VolumeUSD, known.QuoteUSDRate
	if !kept.SameFacts(known) {
		return next
	}
	kept.VolumeUSD = either(known.VolumeUSD, next.VolumeUSD)
	kept.QuoteUSDRate = either(known.QuoteUSDRate, next.QuoteUSDRate)
	return kept
}

func keepValue(known, next marketdata.Reading) marketdata.Reading {
	if !next.Rounded().(marketdata.Reading).Value.Equal(known.Rounded().(marketdata.Reading).Value) {
		return next
	}
	next.ValueUSD = either(known.ValueUSD, next.ValueUSD)
	if next.FundingTime == nil {
		next.FundingTime = known.FundingTime
	}
	return next
}
