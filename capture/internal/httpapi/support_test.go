package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/capture"
	"github.com/freQuensy23-coder/Tank/capture/internal/rest"
	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type call struct {
	method, url     string
	params, headers map[string]string
	body            any
	priority        int
	manual          bool
}

type fakeFetcher struct {
	mu     sync.Mutex
	calls  []call
	answer func(ctx context.Context) (*rest.Fetched, error)
}

func (f *fakeFetcher) Fetch(ctx context.Context, method, rawURL string, params, headers map[string]string, body any, priority int) (*rest.Fetched, error) {
	f.mu.Lock()
	f.calls = append(f.calls, call{method, rawURL, params, headers, body, priority, rest.ManualRedirects(ctx)})
	f.mu.Unlock()
	return f.answer(ctx)
}

func (f *fakeFetcher) made() []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

type fakeService struct {
	repair    func(ctx context.Context, token string, start, end time.Time, budget time.Duration) (map[string]captureapi.Repaired, error)
	streams   captureapi.StreamsResponse
	ready     bool
	lastFlush time.Time
	repairs   int
}

func (f *fakeService) Repair(ctx context.Context, token string, start, end time.Time, budget time.Duration) (map[string]captureapi.Repaired, error) {
	f.repairs++
	return f.repair(ctx, token, start, end, budget)
}
func (f *fakeService) Streams() captureapi.StreamsResponse { return f.streams }
func (f *fakeService) Ready() bool                         { return f.ready }
func (f *fakeService) Status() capture.Status {
	return capture.Status{HotTokens: []string{"a:A"}, Members: 2}
}
func (f *fakeService) LastFlush() time.Time { return f.lastFlush }

type fakeLock struct {
	held bool
	lost chan struct{}
}

func (l *fakeLock) Held() bool            { return l.held }
func (l *fakeLock) Lost() <-chan struct{} { return l.lost }

type rig struct {
	t       *testing.T
	fetcher *fakeFetcher
	service *fakeService
	leader  *Leader
	clock   *clock.Fake
	log     *bytes.Buffer
	handler http.Handler
}

func newRig(t *testing.T) *rig {
	r := &rig{
		t: t, fetcher: &fakeFetcher{}, service: &fakeService{}, leader: &Leader{}, clock: testkit.Clock(), log: &bytes.Buffer{},
	}
	r.serve(r.fetcher)
	return r
}

func (r *rig) serve(fetcher Fetcher) {
	r.handler = New(Deps{
		Fetcher: fetcher, Service: r.service, Leader: r.leader, Clock: r.clock, Log: slog.New(slog.NewJSONHandler(r.log, nil)),
	})
}

func (r *rig) lead() *fakeLock {
	lock := &fakeLock{held: true, lost: make(chan struct{})}
	r.leader.Hold(lock)
	return lock
}

func (r *rig) ask(method, path, body string) *httptest.ResponseRecorder {
	out := httptest.NewRecorder()
	r.handler.ServeHTTP(out, httptest.NewRequestWithContext(r.t.Context(), method, path, strings.NewReader(body)))
	return out
}

func (r *rig) refused(out *httptest.ResponseRecorder, status int, want captureapi.Failure) {
	r.t.Helper()
	var got captureapi.Failure
	if err := json.Unmarshal(out.Body.Bytes(), &got); err != nil || out.Code != status || got != want {
		r.t.Fatalf("got %d %s, want %d %+v", out.Code, out.Body, status, want)
	}
}
