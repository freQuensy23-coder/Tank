//go:build integration

package serve_test

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	market "github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/marketdb"
	"github.com/freQuensy23-coder/Tank/internal/pydec"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func (w *world) candles(database string, anchor time.Time, growth map[string]float64) {
	w.t.Helper()
	ctx := testkit.Context(w.t)
	client, err := market.New(os.Getenv("CLICKHOUSE_TEST_URL"), nil, nil, database)
	must(w.t, err)
	defer client.Close()
	known := clock.System{}.Now().UTC().Add(-time.Hour)
	for name, hourly := range growth {
		token, instrument, _ := strings.Cut(name, " ")
		venue, _, _ := strings.Cut(instrument, ":")
		identity := marketdata.Instrument{InstrumentID: instrument, TokenID: token, Venue: venue}
		var found, flow []marketdata.Row
		for minute := -25 * 60; minute < 73*60; minute++ {
			price := func(after int) pydec.Dec {
				return pydec.MustParse(fmt.Sprintf("%.8f", 100*math.Exp(hourly*float64(after)/60)))
			}
			volume := pydec.MustParse("1000")
			start, end := price(minute), price(minute+1)
			found = append(found, marketdata.Kline{
				Instrument: identity, OpenTime: anchor.Add(time.Duration(minute) * time.Minute), O: start, H: pydec.Max(start, end), L: pydec.Min(start, end), C: end,
				VolumeNative: pydec.MustParse("10"), VolumeUSD: &volume, Complete: true,
			})
			trade := fmt.Sprintf(`{"trade_id":"%d","price":"%s","ts":"%s"}`, minute, end,
				anchor.Add(time.Duration(minute)*time.Minute+59*time.Second).Format(time.RFC3339))
			flow = append(flow, marketdata.FlowBar{
				Instrument: identity, MinuteStart: anchor.Add(time.Duration(minute) * time.Minute), BuyQty: pydec.MustParse("6"),
				SellQty: pydec.MustParse("4"), NBuy: 6, NSell: 4, SumSqQty: pydec.MustParse("10"), Complete: true,
				LastTrade: &trade,
			})
		}
		must(w.t, marketdb.Insert(ctx, client, database, marketdata.FlowBarsTable, flow, known, 1))
		must(w.t, marketdb.Insert(ctx, client, database, marketdata.KlinesTable, found, known, 1))
	}
}

func inside(value any, path ...any) any {
	for _, step := range path {
		switch step := step.(type) {
		case string:
			document, _ := value.(object)
			value = document[step]
		case int:
			list, _ := value.([]any)
			if step >= len(list) {
				return nil
			}
			value = list[step]
		}
	}
	return value
}

func TestTheReactionCommandMeasuresEveryMomentOfAnOldEvent(t *testing.T) {
	w := newSharedWorld(t)
	anchor := clock.System{}.Now().UTC().Truncate(time.Minute).Add(-5 * 24 * time.Hour)
	w.candles(w.settings[databaseVariable], anchor, map[string]float64{
		"uniswap:UNI binance:spot:UNIUSDT": 0.002, "bitcoin:BTC binance:spot:BTCUSDT": 0.001,
	})
	_, err := w.database.Exec(testkit.Context(t), `INSERT INTO tank.events (event_id, statement, token_ids, entities, lifecycle, stage,
stage_verified, certainty, public_at, public_precision, known_at, last_news_at, class) VALUES ('EVT-1', 'Fee switch',
'{uniswap:UNI}', '[]', 'OPEN', 'LIVE', true, 'HIGH', $1, 'EXACT', $1, $1, 'MATERIAL')`, anchor)
	must(t, err)
	shown := w.told(0, "reaction", "EVT-1")
	hours := map[string]float64{
		"PRE_24H": 24, "PRE_4H": 4, "PRE_1H": 1, "POST_15M": 0.25, "POST_1H": 1, "POST_4H": 4, "POST_24H": 24, "POST_72H": 72,
	}
	var tokens []string
	for i := range inside(shown, "tokens").([]any) {
		token := inside(shown, "tokens", i, "token_id").(string)
		tokens = append(tokens, token)
		for j := range inside(shown, "tokens", i, "checkpoints").([]any) {
			one := inside(shown, "tokens", i, "checkpoints", j)
			name := inside(one, "checkpoint").(string)
			growth := map[string]float64{"uniswap:UNI": 0.002, "bitcoin:BTC": 0.001}[token]
			if growth == 0 {
				continue
			}
			moved, measured := inside(one, "values", "r_raw").(float64)
			if want := math.Expm1(growth * hours[name]); !measured || math.Abs(moved-want) > 1e-3*math.Max(want, 0.01) {
				text, _ := json.Marshal(inside(one, "values", "reasons"))
				t.Errorf("%s %s: want %f\n%s", token, name, want, text)
			}
		}
	}
	if !slices.Equal(tokens, []string{"bitcoin:BTC", "ethereum:ETH", "uniswap:UNI"}) {
		t.Errorf("tokens %v", tokens)
	}
	w.sound()
}
