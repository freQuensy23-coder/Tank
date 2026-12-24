package httpx

import (
	"math"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"
)

func RetryAfter(h http.Header, now time.Time) (d time.Duration, ok bool) {
	value := strings.TrimSpace(h.Get("Retry-After"))
	if value == "" {
		return 0, false
	}
	if seconds, err := strconv.ParseFloat(value, 64); err == nil || math.IsInf(seconds, 0) {
		return durationOf(seconds)
	}
	for _, layout := range []string{http.TimeFormat, time.RFC1123Z, time.RFC850, time.RFC3339} {
		if at, err := time.Parse(layout, value); err == nil {
			return at.Sub(now), true
		}
	}
	if at, err := mail.ParseDate(value); err == nil {
		return at.Sub(now), true
	}
	return 0, false
}

func durationOf(seconds float64) (time.Duration, bool) {
	nanoseconds := seconds * float64(time.Second)
	switch {
	case math.IsNaN(seconds):
		return 0, false
	case nanoseconds >= math.MaxInt64:
		return math.MaxInt64, true
	case nanoseconds <= math.MinInt64:
		return math.MinInt64, true
	}
	return time.Duration(nanoseconds), true
}

func IsExchangeHost(host string) bool {
	switch strings.ToLower(host) {
	case "api.binance.com",
		"fapi.binance.com",
		"www.binance.com",
		"data.binance.vision",
		"api.exchange.coinbase.com",
		"api.kraken.com",
		"www.okx.com",
		"openapi.okx.com",
		"api.bybit.com",
		"api.hyperliquid.xyz":
		return true
	}
	return false
}
