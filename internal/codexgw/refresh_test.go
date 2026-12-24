package codexgw

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const question = `{"model":"gpt-6.1-sol","input":[{"role":"user","content":"test"}],"stream":true}`

func respondWith(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

func renewed(access string) *http.Response {
	return respondWith(http.StatusOK, `{"access_token":"`+access+`","refresh_token":"FAKE-rotated"}`)
}

func (r *rig) ask(ctx context.Context, body string) (status int, text string) {
	r.t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://in-process/v1/responses", strings.NewReader(body))
	if err != nil {
		r.t.Fatal(err)
	}
	resp, err := r.gateway.RoundTripper().RoundTrip(req)
	if err != nil {
		return 0, err.Error()
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, err.Error()
	}
	return resp.StatusCode, string(raw)
}

func (r *rig) askTogether(count int) []int {
	statuses := make([]int, count)
	var group sync.WaitGroup
	for i := range statuses {
		group.Go(func() { statuses[i], _ = r.ask(r.t.Context(), question) })
	}
	group.Wait()
	return statuses
}

func (r *rig) waitForTasks(count int) {
	for {
		r.gateway.mu.Lock()
		waiting := len(r.gateway.tasks)
		r.gateway.mu.Unlock()
		if waiting >= count {
			return
		}
		runtime.Gosched()
	}
}

func isToken(req *http.Request) bool { return req.URL.String() == tokenURL }

func checkAll(t *testing.T, statuses []int, want int) {
	t.Helper()
	for i, status := range statuses {
		if status != want {
			t.Errorf("reply %d has status %d, want %d", i, status, want)
		}
	}
}

func TestPort_test_expired_refresh_singleflight_atomic_preservation_and_no_cookie(t *testing.T) {
	next := fakeJWT(nextExpiry)
	var refreshes, calls atomic.Int32
	document := strings.Replace(authFile(fakeJWT(pastExpiry)), `"tokens":{`, `"operator_extra":{"keep":true},"tokens":{"extra":"preserve",`, 1)
	var r *rig
	r = newRig(t, document,
		"", testkit.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.Header.Get("Cookie") != "" {
				t.Error("a cookie was sent")
			}
			if isToken(req) {
				refreshes.Add(1)
				r.waitForTasks(20)
				resp := renewed(next)
				resp.Header.Set("Set-Cookie", "oauthsecret=never-forward")
				return resp, nil
			}
			calls.Add(1)
			if got := req.Header.Get("Authorization"); got != "Bearer "+next {
				t.Errorf("the call used %q", got)
			}
			return respondWith(http.StatusOK, `{}`), nil
		}))
	if err := os.Chmod(r.path, 0o644); err != nil {
		t.Fatal(err)
	}
	checkAll(t, r.askTogether(20), http.StatusOK)
	if refreshes.Load() != 1 || calls.Load() != 20 {
		t.Errorf("%d refreshes and %d calls", refreshes.Load(), calls.Load())
	}
	stored := r.read()
	if record.Path(stored, "operator_extra", "keep") != true || record.Path(stored, "tokens", "extra") != "preserve" ||
		record.Path(stored, "tokens", "refresh_token") != "FAKE-rotated" || record.Path(stored, "tokens", "access_token") != next {
		t.Errorf("stored %v", stored)
	}
	info, err := os.Stat(r.path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode())
	}
	checkNoTemporary(t, r)
}

func checkNoTemporary(t *testing.T, r *rig) {
	t.Helper()
	left, err := filepath.Glob(filepath.Join(filepath.Dir(r.path), ".auth-*"))
	if err != nil || len(left) > 0 {
		t.Errorf("temporary files %v, %v", left, err)
	}
}

func TestPort_test_concurrent_stale_401_does_not_rotate_new_refresh_again(t *testing.T) {
	old, next := fakeJWT(farExpiry), fakeJWT(nextExpiry)
	var refreshes, stale atomic.Int32
	allStale, refreshed := make(chan struct{}), make(chan struct{})
	r := newRig(t, authFile(old), "", testkit.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if isToken(req) {
			if refreshes.Add(1) == 1 {
				close(refreshed)
			}
			return renewed(next), nil
		}
		if req.Header.Get("Authorization") != "Bearer "+old {
			return respondWith(http.StatusOK, `{}`), nil
		}
		ordinal := stale.Add(1)
		if ordinal == 8 {
			close(allStale)
		}
		<-allStale
		if ordinal != 8 {
			<-refreshed
		}
		return respondWith(http.StatusUnauthorized, ""), nil
	}))
	checkAll(t, r.askTogether(8), http.StatusOK)
	if refreshes.Load() != 1 {
		t.Errorf("%d refreshes", refreshes.Load())
	}
}

func TestPort_test_refresh_failures_static_safe_and_auth_unmodified(t *testing.T) {
	document := authFile(fakeJWT(pastExpiry))
	var refreshes atomic.Int32
	r := newRig(t, document, "", testkit.RoundTripFunc(func(*http.Request) (*http.Response, error) {
		refreshes.Add(1)
		return respondWith(http.StatusInternalServerError, "FAKE-refresh"), nil
	}))
	checkAll(t, r.askTogether(8), http.StatusServiceUnavailable)
	if refreshes.Load() != 1 {
		t.Errorf("%d refreshes", refreshes.Load())
	}
	r.clock.Advance(sharedFailure)
	if status, text := r.ask(t.Context(), question); status != http.StatusServiceUnavailable || strings.Contains(text, "FAKE") {
		t.Errorf("reply %d %s", status, text)
	}
	if refreshes.Load() != 2 {
		t.Errorf("%d refreshes after a second", refreshes.Load())
	}
	if raw, err := os.ReadFile(r.path); err != nil || string(raw) != document {
		t.Errorf("the file changed: %v", err)
	}
}

func TestPort_test_cancelled_refresh_caller_still_persists_provider_rotation(t *testing.T) {
	started, finish := make(chan struct{}), make(chan struct{})
	s := start(t, newRig(t, authFile(fakeJWT(pastExpiry)), testKey, testkit.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		close(started)
		select {
		case <-finish:
			return renewed(fakeJWT(nextExpiry)), nil
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
	})))
	caller, cancel := context.WithCancel(t.Context())
	asked := make(chan string, 1)
	go func() {
		_, text := s.ask(caller, question)
		asked <- text
	}()
	<-started
	cancel()
	if text := <-asked; text != context.Canceled.Error() {
		t.Errorf("the cancelled caller got %q", text)
	}
	stopped := s.stopping()
	close(finish)
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	if got := record.Path(s.read(), "tokens", "refresh_token"); got != "FAKE-rotated" {
		t.Errorf("stored %v", got)
	}
}

func TestPort_test_atomic_write_failure_keeps_old_auth(t *testing.T) {
	document := authFile(fakeJWT(pastExpiry))
	r := newRig(t, document, "", testkit.RoundTripFunc(func(*http.Request) (*http.Response, error) {
		return renewed(fakeJWT(nextExpiry)), nil
	}))
	r.gateway.rename = func(string, string) error { return errors.New("FAKE-refresh secret must not reach error") }
	status, text := r.ask(t.Context(), question)
	if status != http.StatusServiceUnavailable || !strings.Contains(text, `"codex_auth_write_failed"`) || strings.Contains(text, "FAKE") {
		t.Errorf("reply %d %s", status, text)
	}
	if raw, err := os.ReadFile(r.path); err != nil || string(raw) != document {
		t.Errorf("the file changed: %v", err)
	}
	checkNoTemporary(t, r)
}

func TestRefreshEndsAtItsTimeLimit(t *testing.T) {
	var refreshes atomic.Int32
	r := newRig(t, authFile(fakeJWT(pastExpiry)), "", testkit.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		refreshes.Add(1)
		<-req.Context().Done()
		return nil, req.Context().Err()
	}))
	r.gateway.credentialsLimit = 30 * time.Millisecond
	for range 2 {
		if status, text := r.ask(t.Context(), question); status != http.StatusServiceUnavailable || !strings.Contains(text, `"codex_refresh_timeout"`) {
			t.Errorf("reply %d %s", status, text)
		}
	}
	if refreshes.Load() != 2 {
		t.Errorf("%d refreshes: a timeout is not a shared failure", refreshes.Load())
	}
	r.gateway.refreshing <- struct{}{}
	if _, text := r.ask(t.Context(), question); !strings.Contains(text, `"codex_refresh_timeout"`) {
		t.Errorf("waiting for another refresh gave %s", text)
	}
}

func TestAuthFileMayNotBeALink(t *testing.T) {
	r := newRig(t, authFile(fakeJWT(farExpiry)), "", nil)
	link := filepath.Join(filepath.Dir(r.path), "link.json")
	if err := os.Symlink(r.path, link); err != nil {
		t.Fatal(err)
	}
	r.gateway.authPath = link
	if err := r.gateway.Preflight(t.Context()); fault.KindOf(err) != "GatewayError" || err.Error() != "codex_auth_invalid" {
		t.Errorf("error %v", err)
	}
}

func TestNoRefreshStartsAfterTheGatewayStopped(t *testing.T) {
	document := authFile(fakeJWT(pastExpiry))
	r := newRig(t, document, "", untouched(t))
	stopped, stop := context.WithCancel(t.Context())
	stop()
	if err := r.gateway.Run(stopped); err != nil {
		t.Fatal(err)
	}
	status, text := r.ask(t.Context(), question)
	if status != http.StatusBadGateway || !strings.Contains(text, `"codex_gateway_failed"`) {
		t.Errorf("reply %d %s", status, text)
	}
	if raw, err := os.ReadFile(r.path); err != nil || string(raw) != document {
		t.Errorf("the file changed: %v", err)
	}
}

func TestACancelledCallerStartsNoRefresh(t *testing.T) {
	r := newRig(t, authFile(fakeJWT(pastExpiry)), "", testkit.RoundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("a refresh was started")
		return renewed(fakeJWT(nextExpiry)), nil
	}))
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, text := r.ask(cancelled, question); text != context.Canceled.Error() {
		t.Errorf("reply %q", text)
	}
	stopped, stop := context.WithCancel(t.Context())
	stop()
	if err := r.gateway.Run(stopped); err != nil {
		t.Error(err)
	}
}
