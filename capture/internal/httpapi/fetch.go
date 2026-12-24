package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/freQuensy23-coder/Tank/capture/internal/rest"
	"github.com/freQuensy23-coder/Tank/internal/budget"
	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const (
	fetchBudget   = 45 * time.Second
	fetchPriority = -1
)

func (s server) fetch(w http.ResponseWriter, r *http.Request) {
	var request captureapi.FetchRequest
	if !read(w, r, &request) {
		return
	}
	target, err := url.Parse(request.URL)
	if err != nil || !rest.Allowed(target) {
		refuse(w, http.StatusBadRequest, captureapi.ReasonHostNotAllowed)
		return
	}
	method := strings.ToUpper(request.Method)
	if method == "" {
		method = http.MethodGet
	}
	if method != http.MethodGet && method != http.MethodPost {
		refuse(w, http.StatusBadRequest, captureapi.ReasonMethodNotAllowed)
		return
	}
	body, err := payload(request.Body)
	if err != nil {
		refuse(w, http.StatusBadRequest, ReasonInvalidRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), fetchBudget)
	defer cancel()
	if request.Redirects == captureapi.RedirectsManual {
		ctx = rest.WithManualRedirects(ctx)
	}
	got, err := s.Fetcher.Fetch(ctx, method, request.URL, request.Params, request.Headers, body, fetchPriority)
	if err != nil {
		status, failure := failureOf(err)
		s.Log.Warn("fetch failed", "source", request.SourceID, "host", target.Hostname(), "reason", failure.Reason, "class", fault.KindOf(err))
		reply(w, status, failure)
		return
	}
	reply(w, http.StatusOK, s.fetched(got))
}

func payload(raw json.RawMessage) (any, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var body any
	err := decoder.Decode(&body)
	return body, err
}

func (s server) fetched(got *rest.Fetched) captureapi.FetchResponse {
	sum := sha256.Sum256(got.Body)
	response := captureapi.FetchResponse{
		StatusCode: got.Status, ContentType: got.ContentType, FetchedAt: s.Clock.Now(), SHA256: hex.EncodeToString(sum[:]),
	}
	if got.Location != "" {
		response.Location = &got.Location
	}
	if utf8.Valid(got.Body) {
		response.Body = string(got.Body)
	} else {
		response.BodyB64 = got.Body
	}
	return response
}

func failureOf(err error) (int, captureapi.Failure) {
	var banned *budget.BannedError
	var limited *rest.RateLimitedError
	switch {
	case errors.Is(err, rest.ErrHostNotAllowed):
		return http.StatusBadRequest, captureapi.Failure{Reason: captureapi.ReasonHostNotAllowed}
	case errors.Is(err, rest.ErrTooLarge):
		return http.StatusBadGateway, captureapi.Failure{Reason: captureapi.ReasonTooLarge}
	case errors.As(err, &banned):
		return http.StatusBadGateway, captureapi.Failure{Reason: captureapi.ReasonHostBanned}
	case errors.As(err, &limited):
		return http.StatusTooManyRequests, captureapi.Failure{Reason: captureapi.ReasonRateLimited, RetryAfter: limited.RetryAfter.Seconds()}
	case errors.Is(err, context.DeadlineExceeded):
		return http.StatusGatewayTimeout, captureapi.Failure{Reason: captureapi.ReasonBudgetExhausted}
	case errors.Is(err, context.Canceled):
		return http.StatusServiceUnavailable, captureapi.Failure{Reason: captureapi.ReasonNotLeader}
	}
	return http.StatusBadGateway, captureapi.Failure{Reason: captureapi.ReasonFetchFailed}
}
