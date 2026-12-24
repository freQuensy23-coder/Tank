package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/rest"
	"github.com/freQuensy23-coder/Tank/internal/budget"
	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const page = `{"method":"GET","url":"https://www.okx.com/help/x","source_id":"okx-announcements","headers":{},"params":{},"body":null,"redirects":"manual"}`

func answering(got rest.Fetched) func(context.Context) (*rest.Fetched, error) {
	return func(context.Context) (*rest.Fetched, error) { return &got, nil }
}

func TestAFinishedExchangeIsAnswered(t *testing.T) {
	r := newRig(t)
	r.fetcher.answer = answering(rest.Fetched{Status: 404, ContentType: "text/html", Body: []byte("<b>gone & lost</b>")})
	out := r.ask("POST", "/fetch", page)
	want := `{"status_code":404,"content_type":"text/html","location":null,"fetched_at":"2026-12-24T00:00:00Z",` +
		`"sha256":"56e249b14085840147ffc99fa4947774ff1c643c243ea5bbc6f86c564f8f8721","body":"<b>gone & lost</b>"}`
	if got := strings.TrimSpace(out.Body.String()); out.Code != http.StatusOK || got != want || out.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("got %d %s", out.Code, got)
	}
	if calls := r.fetcher.made(); len(calls) != 1 || !calls[0].manual || calls[0].priority != -1 || calls[0].body != nil {
		t.Fatalf("%+v", calls)
	}
}

func TestARequestReachesTheVenueAsItWasGiven(t *testing.T) {
	r := newRig(t)
	r.fetcher.answer = answering(rest.Fetched{Status: 200})
	r.ask("POST", "/fetch", `{"method":"post","url":"https://api.hyperliquid.xyz/info","headers":{"X-A":"b"},"params":{"q":"1"},"body":{"type":"meta","n":12345678901234567890},"redirects":"follow"}`)
	r.ask("POST", "/fetch", `{"url":"https://openapi.okx.com/api/v5/x"}`)
	calls := r.fetcher.made()
	if len(calls) != 2 || calls[1].method != "GET" || calls[0].method != "POST" || calls[0].manual {
		t.Fatalf("%+v", calls)
	}
	body, err := json.Marshal(calls[0].body)
	if err != nil || string(body) != `{"n":12345678901234567890,"type":"meta"}` || calls[0].headers["X-A"] != "b" || calls[0].params["q"] != "1" {
		t.Fatalf("%s %+v", body, calls[0])
	}
}

func TestABodyThatIsNotTextTravelsAsBase64(t *testing.T) {
	r := newRig(t)
	location := "https://www.okx.com/next"
	r.fetcher.answer = answering(rest.Fetched{Status: 302, Location: location, Body: []byte{0xff, 0x00, 0x01}})
	var got map[string]any
	if err := json.Unmarshal(r.ask("POST", "/fetch", page).Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if _, text := got["body"]; text || got["body_b64"] != "/wAB" || got["location"] != location {
		t.Fatalf("%v", got)
	}
}

func TestEveryReasonOfTheTable(t *testing.T) {
	limited := &rest.RateLimitedError{Host: "www.okx.com", RetryAfter: 12500 * time.Millisecond, Cause: context.DeadlineExceeded}
	for _, c := range []struct {
		err    error
		status int
		want   captureapi.Failure
	}{
		{rest.ErrHostNotAllowed, 400, captureapi.Failure{Reason: "FETCH_HOST_NOT_ALLOWED"}},
		{limited, 429, captureapi.Failure{Reason: "RATE_LIMITED", RetryAfter: 12.5}},
		{errors.New("www.okx.com: ReadError"), 502, captureapi.Failure{Reason: "FETCH_FAILED"}},
		{rest.ErrTooLarge, 502, captureapi.Failure{Reason: "RESPONSE_TOO_LARGE"}},
		{&budget.BannedError{Host: "www.okx.com"}, 502, captureapi.Failure{Reason: "HOST_BANNED"}},
		{fmt.Errorf("waiting: %w", context.DeadlineExceeded), 504, captureapi.Failure{Reason: "REQUEST_BUDGET_EXHAUSTED"}},
		{context.Canceled, 503, captureapi.Failure{Reason: "NOT_LEADER"}},
	} {
		r := newRig(t)
		r.fetcher.answer = func(context.Context) (*rest.Fetched, error) { return nil, c.err }
		r.refused(r.ask("POST", "/fetch", page), c.status, c.want)
		if strings.Contains(r.log.String(), "help/x") || !strings.Contains(r.log.String(), c.want.Reason) {
			t.Fatalf("log %s", r.log)
		}
	}
}

func TestRefusedRequestsNeverReachAVenue(t *testing.T) {
	for _, c := range []struct {
		body, reason string
		status       int
	}{
		{`{"url":"https://evil.example/"}`, "FETCH_HOST_NOT_ALLOWED", 400},
		{`{"url":"http://www.okx.com/"}`, "FETCH_HOST_NOT_ALLOWED", 400},
		{`{"url":"https://www.okx.com/%zz"}`, "FETCH_HOST_NOT_ALLOWED", 400},
		{`{"method":"DELETE","url":"https://evil.example/"}`, "FETCH_HOST_NOT_ALLOWED", 400},
		{`{"method":"DELETE","url":"https://www.okx.com/"}`, "FETCH_METHOD_NOT_ALLOWED", 400},
		{`{"url":`, "INVALID_REQUEST", 400},
		{`{"url":"` + strings.Repeat("x", 1<<20) + `"}`, "INVALID_REQUEST", 413},
	} {
		r := newRig(t)
		r.refused(r.ask("POST", "/fetch", c.body), c.status, captureapi.Failure{Reason: c.reason})
		if len(r.fetcher.made()) != 0 {
			t.Fatalf("%.60s was sent", c.body)
		}
	}
}

func exchange(t *testing.T, r *rig, handler http.HandlerFunc) {
	client := rest.NewClient("TankV0/1.0 (test)", budget.NewGate(budget.NewMemoryLedger(nil), "test"), clock.System{})
	client.HTTP.Transport = testkit.Transport(t, handler)
	r.serve(client)
}

func TestARedirectToAHostThatIsNotAllowedIsRefused(t *testing.T) {
	r, hops := newRig(t), []string{}
	exchange(t, r, func(w http.ResponseWriter, req *http.Request) {
		hops = append(hops, req.Host)
		http.Redirect(w, req, "https://evil.example/page", http.StatusFound)
	})
	r.refused(r.ask("POST", "/fetch", strings.Replace(page, "manual", "follow", 1)), 400, captureapi.Failure{Reason: "FETCH_HOST_NOT_ALLOWED"})
	if !reflect.DeepEqual(hops, []string{"www.okx.com"}) {
		t.Fatal(hops)
	}
	var got captureapi.FetchResponse
	if err := json.Unmarshal(r.ask("POST", "/fetch", page).Body.Bytes(), &got); err != nil || got.Location == nil || *got.Location != "https://evil.example/page" || got.StatusCode != 302 {
		t.Fatalf("a manual redirect is an answer: %+v %v", got, err)
	}
}

func TestABannedHostIsReported(t *testing.T) {
	r := newRig(t)
	exchange(t, r, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	r.refused(r.ask("POST", "/fetch", page), 502, captureapi.Failure{Reason: "HOST_BANNED"})
}

func TestACallerThatHangsUpEndsTheFetch(t *testing.T) {
	r := newRig(t)
	entered, ended := make(chan struct{}), make(chan error, 1)
	r.fetcher.answer = func(ctx context.Context) (*rest.Fetched, error) {
		close(entered)
		<-ctx.Done()
		ended <- ctx.Err()
		return nil, ctx.Err()
	}
	hangUp(t, r.handler, "/fetch", page, entered)
	if err := <-ended; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func hangUp(t *testing.T, handler http.Handler, path, body string, entered <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, testkit.Server(t, handler).URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	left := make(chan struct{})
	go func() {
		defer close(left)
		<-entered
		cancel()
	}()
	response, err := http.DefaultClient.Do(request)
	if err == nil {
		_ = response.Body.Close()
		t.Fatalf("the caller got %d", response.StatusCode)
	}
	<-left
}
