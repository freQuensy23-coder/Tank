package httpx

import (
	"math"
	"net/http"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/cases"

	"github.com/freQuensy23-coder/Tank/internal/fault"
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

func ValidatePublicURL(raw string) (*url.URL, error) {
	u, err := url.Parse(escapeStrayPercents(raw))
	if err != nil {
		return nil, fault.Value("Invalid URL")
	}
	if u.User != nil {
		password, _ := u.User.Password()
		if u.User.Username() != "" || password != "" {
			return nil, credentialError()
		}
	}
	for _, pair := range strings.Split(u.RawQuery, "&") {
		name, _, _ := strings.Cut(pair, "=")
		if decoded, err := url.QueryUnescape(name); err == nil {
			name = decoded
		}
		if namesCredential(name) {
			return nil, credentialError()
		}
	}
	if u.Scheme != "https" {
		return nil, fault.Value("Only HTTPS evidence fetches are allowed")
	}
	return u, nil
}

func credentialError() error {
	return fault.Value("Credential-bearing URLs cannot be stored as evidence")
}

func namesCredential(name string) bool {
	switch cases.Fold().String(name) {
	case "apikey", "api_key", "access_token", "authorization", "client_secret", "api-token", "auth_token":
		return true
	}
	return false
}

func escapeStrayPercents(raw string) string {
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		b.WriteByte(raw[i])
		if raw[i] == '%' && (i+2 >= len(raw) || !isHex(raw[i+1]) || !isHex(raw[i+2])) {
			b.WriteString("25")
		}
	}
	return b.String()
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}
