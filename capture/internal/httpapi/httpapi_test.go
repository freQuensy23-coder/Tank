package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/capture"
	"github.com/freQuensy23-coder/Tank/capture/internal/rest"
	"github.com/freQuensy23-coder/Tank/internal/captureapi"
)

const window = `{"token_id":"aave:AAVE","start":"2026-12-19T12:00:00Z","end":"2026-12-20T12:00:23.456Z","budget_ms":45000}`

type repairFunc = func(context.Context, string, time.Time, time.Time, time.Duration) (map[string]captureapi.Repaired, error)

func failing(err error) repairFunc {
	return func(context.Context, string, time.Time, time.Time, time.Duration) (map[string]captureapi.Repaired, error) {
		return nil, err
	}
}

func TestARepairIsAnsweredByTheLockHolder(t *testing.T) {
	r := newRig(t)
	r.lead()
	r.service.repair = func(_ context.Context, token string, start, end time.Time, budget time.Duration) (map[string]captureapi.Repaired, error) {
		if token != "aave:AAVE" || !start.Equal(time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)) ||
			!end.Equal(time.Date(2026, 12, 20, 12, 0, 23, 456e6, time.UTC)) || budget != 45*time.Second {
			t.Errorf("%s %s %s %s", token, start, end, budget)
		}
		return map[string]captureapi.Repaired{"binance:spot:AAVEUSDT": {IncompleteBefore: 12}}, nil
	}
	out := r.ask("POST", "/repair", window)
	if want := `{"instruments":{"binance:spot:AAVEUSDT":{"incomplete_before":12,"incomplete_after":0}}}`; out.Code != 200 || strings.TrimSpace(out.Body.String()) != want {
		t.Fatalf("%d %s", out.Code, out.Body)
	}
}

func TestWithoutTheWriterLockNothingIsRepairedOrListed(t *testing.T) {
	refusal := captureapi.Failure{Reason: "NOT_LEADER"}
	r := newRig(t)
	r.refused(r.ask("POST", "/repair", window), 503, refusal)
	r.refused(r.ask("GET", "/streams", ""), 503, refusal)
	r.lead().held = false
	r.refused(r.ask("POST", "/repair", window), 503, refusal)
	r.refused(r.ask("GET", "/streams", ""), 503, refusal)
	if r.service.repairs != 0 {
		t.Fatal("a standby repaired")
	}
	r.fetcher.answer = answering(rest.Fetched{Status: 200})
	if out := r.ask("POST", "/fetch", page); out.Code != 200 {
		t.Fatalf("a standby fetches: %d", out.Code)
	}
}

func TestAFailedRepairIsNotAnAnswer(t *testing.T) {
	for _, c := range []struct {
		err    error
		status int
		reason string
	}{
		{capture.ErrLockNotHeld, 503, "NOT_LEADER"},
		{capture.ErrStopped, 503, "NOT_LEADER"},
		{errors.New("password=secret"), 500, "INTERNAL_ERROR"},
	} {
		r := newRig(t)
		r.lead()
		r.service.repair = failing(c.err)
		r.refused(r.ask("POST", "/repair", window), c.status, captureapi.Failure{Reason: c.reason})
		if strings.Contains(r.log.String(), "secret") {
			t.Fatal(r.log)
		}
	}
	r := newRig(t)
	r.lead()
	for _, request := range []string{
		`{"start":"yesterday"}`, `{}`,
		`{"token_id":"aave:AAVE","end":"2026-12-20T12:00:00Z","budget_ms":45000}`,
		`{"token_id":"aave:AAVE","start":"2026-12-19T12:00:00Z","budget_ms":45000}`,
	} {
		r.service.repair = failing(errors.New("reached the service"))
		r.refused(r.ask("POST", "/repair", request), 400, captureapi.Failure{Reason: "INVALID_REQUEST"})
	}
}

func TestACallerThatHangsUpEndsTheRepair(t *testing.T) {
	r := newRig(t)
	r.lead()
	entered, ended := make(chan struct{}), make(chan error, 1)
	r.service.repair = func(ctx context.Context, _ string, _, _ time.Time, _ time.Duration) (map[string]captureapi.Repaired, error) {
		close(entered)
		<-ctx.Done()
		ended <- ctx.Err()
		return nil, nil
	}
	hangUp(t, r.handler, "/repair", window, entered)
	if err := <-ended; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestAPanicIsAnsweredAndLoggedWithoutItsText(t *testing.T) {
	r := newRig(t)
	r.lead()
	r.service.repair = func(context.Context, string, time.Time, time.Time, time.Duration) (map[string]captureapi.Repaired, error) {
		panic("secret")
	}
	r.refused(r.ask("POST", "/repair", window), 500, captureapi.Failure{Reason: "INTERNAL_ERROR"})
	if log := r.log.String(); strings.Contains(log, "secret") || !strings.Contains(log, `"class":"Panic"`) || !strings.Contains(log, "httpapi_test.go") {
		t.Fatal(log)
	}
}

func TestStreamsAreListedAsTheyAre(t *testing.T) {
	r := newRig(t)
	r.lead()
	now := r.clock.Now()
	r.service.streams = captureapi.StreamsResponse{Now: now, Writer: "tank-capture", Streams: []captureapi.StreamState{
		{InstrumentID: "a", Stream: "WS", State: "CONNECTED", UpdatedAt: now},
	}}
	var got captureapi.StreamsResponse
	if err := json.Unmarshal(r.ask("GET", "/streams", "").Body.Bytes(), &got); err != nil || got.Writer != "tank-capture" || !got.Now.Equal(now) || len(got.Streams) != 1 || !got.Streams[0].UpdatedAt.Equal(now) {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestHealthNamesWhatIsMissing(t *testing.T) {
	r := newRig(t)
	check := func(path string, status int, text string) {
		t.Helper()
		if out := r.ask("GET", path, ""); out.Code != status || strings.TrimSpace(out.Body.String()) != text {
			t.Fatalf("%s: %d %s", path, out.Code, out.Body)
		}
	}
	check("/healthz", 503, "standby: waiting for the writer lock")
	check("/readyz", 503, "streams connecting")
	r.service.ready = true
	check("/readyz", 200, "ready")
	lock := r.lead()
	check("/healthz", 503, "no recent market flush")
	r.service.lastFlush = r.clock.Now().Add(-30 * time.Second)
	check("/healthz", 200, "ok")
	r.service.lastFlush = r.clock.Now().Add(-31 * time.Second)
	check("/healthz", 503, "no recent market flush")
	lock.held = false
	check("/healthz", 503, "re-acquiring the writer lock")
	close(lock.lost)
	check("/healthz", 503, "another writer holds the writer lock")
	check("/debug/pprof/", 404, "404 page not found")

	var status map[string]any
	if err := json.Unmarshal(r.ask("GET", "/status", "").Body.Bytes(), &status); err != nil || status["healthy"] != false ||
		status["reason"] != "another writer holds the writer lock" || status["capture"].(map[string]any)["members"] != 2.0 {
		t.Fatalf("%v %v", status, err)
	}
	if out := r.ask("GET", "/fetch", ""); out.Code != http.StatusMethodNotAllowed {
		t.Fatal(out.Code)
	}
}
