//go:build integration

package store

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/marketdata"
)

func TestExtremeNumbersSurviveTheDatabase(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	digits := func(n int) string {
		var text strings.Builder
		for range n {
			text.WriteByte(byte('0' + random.IntN(10)))
		}
		return text.String()
	}
	values := []string{
		"0", "0E-30", "0.000000000000000001", "0.0000000000000000005", "0.0000000000000000015", "1E-40", "1E+57",
		strings.Repeat("9", 58), strings.Repeat("9", 58) + "." + strings.Repeat("9", 18), "0.1", "1.10", "123456789012345678901234567890.123456789012345678",
	}
	for range 60 {
		values = append(values, "1"+digits(random.IntN(57))+"."+digits(1+random.IntN(25)), "0."+strings.Repeat("0", random.IntN(17))+digits(1+random.IntN(12)))
	}
	m := newMarket(t)
	m.stopMerges(t)
	var rows []marketdata.Row
	for i, text := range values {
		value, negative := dec(text), dec("-"+text)
		candle := kline(i, text)
		candle.VolumeNative, candle.VolumeUSD, candle.QuoteUSDRate = value, &value, &value
		bar := flowBar(i, true)
		bar.BuyQty, bar.SellQty, bar.BuyUSD, bar.SellUSD, bar.H, bar.L, bar.C = value, value, &value, &value, &value, &value, &value
		if len(text) < 30 && !strings.Contains(text, "E+") {
			bar.SumSqQty = value
		}
		reading := mark("1")
		reading.TS, reading.Value, reading.ValueUSD = minuteAt(i), negative, &negative
		rows = append(rows, candle, bar, reading)
	}
	m.write(t, m.restarted(), rows...)
	for _, row := range rows {
		if stored := m.stored(t, row); stored == nil || !row.Rounded().SameFacts(stored) {
			t.Errorf("sent %+v\nstored %+v", row, stored)
		}
	}
	m.write(t, m.restarted(), rows...)
	want := fmt.Sprint(len(values))
	for _, table := range []string{"klines_1m", "flow_bars_1m", "readings"} {
		if got := m.versions(t, table); got != want {
			t.Errorf("%s holds %s versions, want %s", table, got, want)
		}
	}
	if m.log.Len() != 0 {
		t.Error(m.log.String())
	}
}
