package captureclient_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/captureapi"
	"github.com/freQuensy23-coder/Tank/internal/captureclient"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

type addresses []string

func (a addresses) LookupHost(context.Context, string) ([]string, error) { return a, nil }

type unknown struct{}

func (unknown) LookupHost(context.Context, string) ([]string, error) {
	return nil, &net.DNSError{Err: "no such host", Name: "tank-capture"}
}

type transport func(*http.Request) (*http.Response, error)

func (t transport) RoundTrip(r *http.Request) (*http.Response, error) { return t(r) }

type process struct {
	port    string
	calls   []string
	handler http.HandlerFunc
}

func (p *process) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.calls = append(p.calls, r.URL.Path)
	p.handler(w, r)
}

func answer(status int, value any) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(value)
	}
}

func service(t *testing.T, handlers ...http.HandlerFunc) (*captureclient.Client, []*process) {
	t.Helper()
	var hosts addresses
	var processes []*process
	port := "0"
	for i, handler := range handlers {
		host := net.IPv4(127, 0, 0, byte(i+1)).String()
		listener, err := net.Listen("tcp", net.JoinHostPort(host, port))
		if err != nil {
			t.Fatal(err)
		}
		_, port, _ = net.SplitHostPort(listener.Addr().String())
		p := &process{port: port, handler: handler}
		server := httptest.NewUnstartedServer(p)
		_ = server.Listener.Close()
		server.Listener = listener
		server.Start()
		t.Cleanup(server.Close)
		hosts, processes = append(hosts, host), append(processes, p)
	}
	return client(t, captureclient.Deps{Port: port, Resolver: hosts}), processes
}

func client(t *testing.T, d captureclient.Deps) *captureclient.Client {
	t.Helper()
	c, err := captureclient.New(d)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestFetchSendsTheRequestAndReturnsTheStoredAnswer(t *testing.T) {
	var got captureapi.FetchRequest
	where := "https://www.okx.com/next"
	c, _ := service(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&got) != nil {
			t.Errorf("unexpected request %s", r.Method)
		}
		answer(200, captureapi.FetchResponse{StatusCode: 302, ContentType: "text/html", Location: &where, BodyB64: []byte{0xff}})(w, r)
	})
	found, err := c.Fetch(t.Context(), captureapi.FetchRequest{
		URL: "https://www.okx.com/help", SourceID: "okx", Redirects: captureapi.RedirectsManual, Body: json.RawMessage(`{"a":1}`),
		Headers: map[string]string{"If-None-Match": "x", "if-modified-since": "y", "Accept": "z"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if found.StatusCode != 302 || *found.Location != where || string(found.BodyB64) != "\xff" {
		t.Fatalf("%+v", found)
	}
	if got.Method != "GET" || got.Redirects != "manual" || string(got.Body) != `{"a":1}` || len(got.Headers) != 1 || got.Headers["Accept"] != "z" {
		t.Fatalf("%+v", got)
	}
}

func TestFetchFailuresKeepTheirPythonKind(t *testing.T) {
	for _, tc := range []struct {
		status  int
		failure captureapi.Failure
		timeout bool
	}{
		{400, captureapi.Failure{Reason: captureapi.ReasonHostNotAllowed}, false},
		{502, captureapi.Failure{Reason: captureapi.ReasonHostBanned}, false},
		{504, captureapi.Failure{Reason: captureapi.ReasonBudgetExhausted}, true},
		{500, captureapi.Failure{}, true},
	} {
		c, _ := service(t, answer(tc.status, tc.failure))
		_, err := c.Fetch(t.Context(), captureapi.FetchRequest{URL: "https://www.okx.com/"})
		reason := tc.failure.Reason
		if reason == "" {
			reason = captureapi.ReasonNoAnswer
		}
		if err == nil || err.Error() != "tank-capture fetch: "+reason || httpx.IsTimeout(err) != tc.timeout || !httpx.IsTransport(err) {
			t.Errorf("%s: %v", reason, err)
		}
	}
	c, _ := service(t, answer(429, captureapi.Failure{Reason: captureapi.ReasonRateLimited, RetryAfter: 12.5}))
	_, err := c.Fetch(t.Context(), captureapi.FetchRequest{URL: "https://www.okx.com/"})
	var limited *contracts.RateLimitedError
	if !errors.As(err, &limited) || limited.After != 12500*time.Millisecond || !httpx.IsTransport(err) {
		t.Fatalf("%v", err)
	}
}

func TestFetchNeedsHTTPS(t *testing.T) {
	c, processes := service(t, answer(200, nil))
	_, err := c.Fetch(t.Context(), captureapi.FetchRequest{URL: "http://www.okx.com/"})
	if fault.KindOf(err) != string(fault.TransportError) || len(processes[0].calls) != 0 {
		t.Fatalf("%v %v", err, processes[0].calls)
	}
}

func TestRepairFindsTheLeaderAndRemembersIt(t *testing.T) {
	standby := answer(503, captureapi.Failure{Reason: captureapi.ReasonNotLeader})
	var got captureapi.RepairRequest
	c, processes := service(t, standby, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		answer(200, captureapi.RepairResponse{Instruments: map[string]captureapi.Repaired{"i": {IncompleteBefore: 12}}})(w, r)
	})
	start := testkit.Now().Add(90 * time.Second)
	end := testkit.Now().Add(time.Hour + 23456*time.Millisecond)
	for range 2 {
		found, err := c.Repair(t.Context(), "aave:AAVE", start, end, 45*time.Second)
		if err != nil || found["i"].IncompleteBefore != 12 {
			t.Fatalf("%v %v", found, err)
		}
	}
	if len(processes[0].calls) != 1 || len(processes[1].calls) != 2 {
		t.Fatalf("%v %v", processes[0].calls, processes[1].calls)
	}
	if !got.Start.Equal(testkit.Now().Add(time.Minute)) || !got.End.Equal(end) || got.BudgetMS != 45000 || got.TokenID != "aave:AAVE" {
		t.Fatalf("%+v", got)
	}
}

func TestRepairWithoutALeaderSaysSo(t *testing.T) {
	standby := answer(503, captureapi.Failure{Reason: captureapi.ReasonNotLeader})
	c, _ := service(t, standby, standby)
	if _, err := c.Repair(t.Context(), "a", testkit.Now(), testkit.Now(), 0); err == nil || err.Error() != captureapi.ReasonNotLeader {
		t.Fatal(err)
	}
}

func TestAQuietStreamCountsAsConnectedAndAStaleOneDoesNot(t *testing.T) {
	now := testkit.Now()
	quiet := now.Add(-time.Hour)
	c, _ := service(t, answer(200, captureapi.StreamsResponse{Now: now, Streams: []captureapi.StreamState{
		{InstrumentID: "quiet", State: "CONNECTED", UpdatedAt: now.Add(-30 * time.Second), LastMessageAt: &quiet, LastTradeTS: &quiet},
		{InstrumentID: "stale", State: "CONNECTED", UpdatedAt: now.Add(-30*time.Second - time.Microsecond), LastTradeTS: &quiet},
	}}))
	streams, answered := c.Streams(t.Context())
	if !answered || len(streams) != 2 || streams[0].State != "CONNECTED" || streams[1].State == "CONNECTED" || streams[1].LastTradeTS == nil {
		t.Fatalf("%v %+v", answered, streams)
	}
}

func TestStreamsMoveToTheNextAddressWhenOneIsGone(t *testing.T) {
	_, processes := service(t, answer(200, captureapi.StreamsResponse{}))
	c := client(t, captureclient.Deps{Port: processes[0].port, Resolver: addresses{"127.0.0.9", "127.0.0.1"}})
	if _, answered := c.Streams(t.Context()); !answered {
		t.Fatal("the living process was not asked")
	}
}

func TestCaptureGoneEveryCallEndsInTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hangs := transport(func(r *http.Request) (*http.Response, error) {
			<-r.Context().Done()
			return nil, r.Context().Err()
		})
		c := client(t, captureclient.Deps{Resolver: addresses{"10.0.0.1", "10.0.0.2"}, Transport: hangs})
		took := func(want time.Duration, call func()) {
			t.Helper()
			began := (clock.System{}).Mono()
			call()
			if spent := (clock.System{}).Mono() - began; spent != want {
				t.Errorf("took %s, want %s", spent, want)
			}
		}
		took(48*time.Second, func() {
			if _, err := c.Fetch(t.Context(), captureapi.FetchRequest{URL: "https://www.okx.com/"}); !httpx.IsTimeout(err) {
				t.Error(err)
			}
		})
		took(47*time.Second, func() {
			if found, err := c.Repair(t.Context(), "a", testkit.Now(), testkit.Now(), 45*time.Second); err == nil || found != nil {
				t.Error(found, err)
			}
		})
		took(2*time.Second, func() {
			if streams, answered := c.Streams(t.Context()); answered || streams != nil {
				t.Error("nothing may count as connected")
			}
		})
	})
}

func TestAnUnknownServiceNameIsNoAnswer(t *testing.T) {
	c := client(t, captureclient.Deps{Resolver: unknown{}})
	_, err := c.Fetch(t.Context(), captureapi.FetchRequest{URL: "https://www.okx.com/"})
	if err == nil || err.Error() != "tank-capture fetch: NO_ANSWER" {
		t.Fatal(err)
	}
}

func TestACancelledCallerGetsItsOwnError(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c, _ := service(t, answer(200, nil))
	if _, err := c.Repair(ctx, "a", testkit.Now(), testkit.Now(), 0); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
