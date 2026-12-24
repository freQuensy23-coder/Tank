package websearch

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	codeNotConfigured    = "NOT_CONFIGURED"
	codeKeyRefused       = "KEY_REFUSED"
	codeCreditsExhausted = "CREDITS_EXHAUSTED"
	codeRateLimit        = "RATE_LIMIT"
	codeTimeout          = "TIMEOUT"
	codeHTTPError        = "HTTP_ERROR"
	codeRequestFailed    = "REQUEST_FAILED"
	codeSearchFailed     = "SEARCH_FAILED"
)

func category(code string) string {
	switch code {
	case codeRateLimit:
		return "SOURCE_RATE_LIMITED"
	case codeKeyRefused, codeCreditsExhausted:
		return "SOURCE_ACCESS_DENIED"
	case codeTimeout:
		return "SOURCE_TIMEOUT"
	case codeHTTPError:
		return "SOURCE_HTTP"
	case codeRequestFailed:
		return "SOURCE_TRANSPORT"
	}
	return "TOOL_EXECUTION"
}

func failed(code, text string, retry bool) *contracts.SearchError {
	return &contracts.SearchError{Code: code, Category: category(code), Text: text, CanRetry: retry}
}

func statusError(status int) *contracts.SearchError {
	switch status {
	case http.StatusOK:
		return nil
	case http.StatusPaymentRequired:
		return failed(codeCreditsExhausted, "Firecrawl credits are exhausted (HTTP 402)", false)
	case http.StatusUnauthorized, http.StatusForbidden:
		return failed(codeKeyRefused, fmt.Sprintf("Firecrawl refused the search (HTTP %d)", status), false)
	case http.StatusRequestTimeout:
		return failed(codeTimeout, "Firecrawl search timed out (HTTP 408)", true)
	case http.StatusTooManyRequests:
		return failed(codeRateLimit, "Firecrawl rate limited the search (HTTP 429)", true)
	}
	return failed(codeHTTPError, fmt.Sprintf("Firecrawl returned HTTP %d", status), status >= http.StatusInternalServerError)
}

type answer struct {
	results []contracts.SearchResult
	credits *int
}

func parse(body []byte) (answer, *contracts.SearchError) {
	malformed := failed(codeSearchFailed, "Firecrawl returned an unreadable search answer", false)
	payload, err := record.DecodeRecord(body)
	if err != nil || payload["success"] != true {
		return answer{}, malformed
	}
	data, ok := payload["data"].(record.Record)
	if !ok {
		return answer{}, malformed
	}
	var rows []any
	if web := data["web"]; record.Truthy(web) {
		if rows, ok = web.([]any); !ok {
			return answer{}, malformed
		}
	}
	found := answer{credits: wholeNumber(payload["creditsUsed"])}
	for _, value := range rows {
		row, ok := value.(record.Record)
		if !ok {
			return answer{}, malformed
		}
		link := pytext.Strip(text(row["url"]))
		if link == "" || len(found.results) == maxResults {
			continue
		}
		found.results = append(found.results, contracts.SearchResult{
			Title: text(row["title"]), URL: link, Description: text(row["description"]),
		})
	}
	return found, nil
}

func text(value any) string {
	if !record.Truthy(value) {
		return ""
	}
	return record.PyStr(value)
}

func wholeNumber(value any) *int {
	number, ok := value.(json.Number)
	if !ok {
		return nil
	}
	whole, err := strconv.ParseInt(number.String(), 10, 64)
	if err != nil || whole > math.MaxInt {
		return nil
	}
	credits := int(whole)
	return &credits
}
