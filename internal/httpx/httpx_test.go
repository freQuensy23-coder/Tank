package httpx_test

import (
	"bufio"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func TestParity_httpx(t *testing.T) {
	args := func(c golden.Case) []any {
		decoded, err := record.Decode(c.Args)
		if err != nil {
			t.Fatal(err)
		}
		return decoded.([]any)
	}
	golden.Run(t, "testdata/golden/httpx.jsonl.gz", map[string]func(golden.Case) (any, error){
		"status_error": func(c golden.Case) (any, error) {
			a := args(c)
			status, _ := record.Int(record.Record{"v": a[0]}, "v")
			if status/100 == 2 {
				return nil, nil
			}
			req, err := http.NewRequest(http.MethodGet, a[1].(string), nil)
			if err != nil {
				return nil, err
			}
			resp := &http.Response{StatusCode: int(status), Header: http.Header{}, Request: req}
			for name, value := range a[2].(record.Record) {
				resp.Header.Set(name, value.(string))
			}
			return httpx.NewStatusError(resp, nil).Error(), nil
		},
		"retry_after": func(c golden.Case) (any, error) {
			wait, ok := httpx.RetryAfter(http.Header{"Retry-After": {args(c)[0].(string)}}, testkit.Now())
			if !ok {
				return nil, nil
			}
			return wait.Seconds(), nil
		},
		"fetch_url": func(c golden.Case) (any, error) {
			_, err := httpx.ValidatePublicURL(args(c)[0].(string))
			return nil, err
		},
		"is_exchange_url": func(c golden.Case) (any, error) {
			u, err := url.Parse(args(c)[0].(string))
			if err != nil {
				return nil, err
			}
			return httpx.IsExchangeHost(u.Hostname()), nil
		},
	}, golden.CompareOptions{IntEqFloat: true})
}

func get(t *testing.T, client *http.Client, address string) (*http.Response, error) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, address, nil)
	if err != nil {
		t.Fatal(err)
	}
	return client.Do(req)
}

func TestDefaultHeadersFollowHttpx(t *testing.T) {
	server := testkit.Server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, "%s|%s|%s|%s", r.Header.Get("Accept"), r.Header.Get("Accept-Encoding"), r.Header.Get("Connection"), r.UserAgent())
	}))
	resp, err := get(t, httpx.NewClient(httpx.Options{UserAgent: "TankV0/1.0 (a@b)", HTTP1Only: true}), server.URL)
	if err != nil {
		t.Fatal(err)
	}
	body, err := httpx.ReadLimited(resp, 1000)
	if err != nil || string(body) != "*/*|gzip, deflate, zstd|keep-alive|TankV0/1.0 (a@b)" {
		t.Fatalf("%q %v", body, err)
	}
}

func packed(t *testing.T, encoding, text string) []byte {
	t.Helper()
	var out bytes.Buffer
	var w io.WriteCloser
	var err error
	switch encoding {
	case "gzip":
		w = gzip.NewWriter(&out)
	case "deflate":
		w = zlib.NewWriter(&out)
	case "raw":
		w, err = flate.NewWriter(&out, 6)
	case "zstd":
		w, err = zstd.NewWriter(&out)
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, text); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestEncodedAnswersAreDecoded(t *testing.T) {
	text := strings.Repeat("body ", 1000)
	answers := map[string]struct {
		header string
		body   []byte
	}{
		"gzip":  {"gzip", packed(t, "gzip", text)},
		"zlib":  {"deflate", packed(t, "deflate", text)},
		"raw":   {"deflate", packed(t, "raw", text)},
		"zstd":  {"zstd", packed(t, "zstd", text)},
		"twice": {"gzip, zstd", packed(t, "zstd", string(packed(t, "gzip", text)))},
		"plain": {"", []byte(text)},
		"other": {"br", []byte(text)},
	}
	server := testkit.Server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if answer, ok := answers[r.URL.Path[1:]]; ok {
			if answer.header != "" {
				w.Header().Set("Content-Encoding", answer.header)
			}
			_, _ = w.Write(answer.body)
			return
		}
		w.Header().Set("Content-Encoding", "gzip")
		if r.URL.Path == "/broken" {
			_, _ = io.WriteString(w, "not gzip at all")
		}
	}))
	client := httpx.NewClient(httpx.Options{})
	for name := range answers {
		resp, err := get(t, client, server.URL+"/"+name)
		if err != nil {
			t.Fatal(err)
		}
		if body, err := httpx.ReadLimited(resp, 1<<20); err != nil || string(body) != text {
			t.Errorf("%s: %d bytes, %v", name, len(body), err)
		}
	}
	resp, err := get(t, client, server.URL+"/empty")
	if err != nil {
		t.Fatal(err)
	}
	if body, err := httpx.ReadLimited(resp, 10); err != nil || len(body) != 0 {
		t.Errorf("empty: %q %v", body, err)
	}
	if resp, err = get(t, client, server.URL+"/broken"); err != nil {
		t.Fatal(err)
	}
	if _, err := httpx.ReadLimited(resp, 100); fault.KindOf(httpx.Classify(err)) != "DecodingError" {
		t.Errorf("broken: %v", err)
	}
}

func TestReadLimitedCountsDecodedBytes(t *testing.T) {
	server := testkit.Server(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "12345")
	}))
	for limit, want := range map[int64]error{4: httpx.ErrTooLarge, 5: nil, 1<<63 - 1: nil} {
		resp, err := get(t, httpx.NewClient(httpx.Options{}), server.URL)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := httpx.ReadLimited(resp, limit); !errors.Is(err, want) {
			t.Errorf("limit %d: %v", limit, err)
		}
	}
}

func TestRedirectsStopAtTheLimitAndDropAuthorization(t *testing.T) {
	other := testkit.Server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, "auth=%q referer=%q", r.Header.Get("Authorization"), r.Referer())
	}))
	server := testkit.Server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/away":
			http.Redirect(w, r, other.URL, http.StatusFound)
		case "/near":
			http.Redirect(w, r, "/end", http.StatusFound)
		default:
			_, _ = fmt.Fprintf(w, "auth=%q referer=%q", r.Header.Get("Authorization"), r.Referer())
		}
	}))
	client := httpx.NewClient(httpx.Options{MaxRedirects: 20})
	if _, err := get(t, client, server.URL+"/loop"); fault.KindOf(httpx.Classify(err)) != "TooManyRedirects" {
		t.Fatalf("%v", err)
	}
	for path, want := range map[string]string{"/near": `auth="Bearer x" referer=""`, "/away": `auth="" referer=""`} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer x")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if body, err := httpx.ReadLimited(resp, 1000); err != nil || string(body) != want {
			t.Errorf("%s: %s %v", path, body, err)
		}
	}
	resp, err := get(t, httpx.NewClient(httpx.Options{}), server.URL+"/near")
	if err != nil || resp.StatusCode != http.StatusFound {
		t.Fatalf("%v %v", resp, err)
	}
	_ = resp.Body.Close()
}

func TestCookiesAreKeptForTheClient(t *testing.T) {
	server := testkit.Server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cookie, err := r.Cookie("a"); err == nil {
			_, _ = io.WriteString(w, cookie.Value)
		}
		http.SetCookie(w, &http.Cookie{Name: "a", Value: "1"})
	}))
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := httpx.NewClient(httpx.Options{Jar: jar})
	for _, want := range []string{"", "1"} {
		resp, err := get(t, client, server.URL)
		if err != nil {
			t.Fatal(err)
		}
		if body, err := httpx.ReadLimited(resp, 10); err != nil || string(body) != want {
			t.Fatalf("%q %v", body, err)
		}
	}
}

func TestReadLimitAppliesToEachReadAndNotToTheWholeAnswer(t *testing.T) {
	release := make(chan struct{})
	step := make(chan struct{})
	server := testkit.Server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/silent" {
			<-release
			return
		}
		flusher := http.NewResponseController(w)
		for range 4 {
			_, _ = io.WriteString(w, "x")
			_ = flusher.Flush()
			if r.URL.Path == "/steady" {
				<-step
			}
		}
		if r.URL.Path == "/stalls" {
			<-release
		}
	}))
	t.Cleanup(func() { close(release) })
	const limit = 400 * time.Millisecond
	client := httpx.NewClient(httpx.Options{Connect: time.Second, Read: limit})

	resp, err := get(t, client, server.URL+"/steady")
	if err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(resp.Body)
	for range 4 {
		if _, err := reader.ReadByte(); err != nil {
			t.Fatal(err)
		}
		pause, cancel := context.WithTimeout(t.Context(), limit*6/10)
		<-pause.Done()
		cancel()
		step <- struct{}{}
	}
	_ = resp.Body.Close()

	if resp, err = get(t, client, server.URL+"/stalls"); err != nil {
		t.Fatal(err)
	}
	if _, err := httpx.ReadLimited(resp, 100); fault.KindOf(httpx.Classify(err)) != "ReadTimeout" || httpx.NotSent(err) {
		t.Fatalf("%v", err)
	}
	if _, err = get(t, client, server.URL+"/silent"); fault.KindOf(httpx.Classify(err)) != "ReadTimeout" || httpx.NotSent(err) {
		t.Fatalf("%v", err)
	}
}

func listen(t *testing.T, serve func(net.Conn)) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go serve(conn)
		}
	}()
	return listener.Addr().String()
}

func TestAStalledUploadEnds(t *testing.T) {
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	address := listen(t, func(conn net.Conn) {
		<-done
		_ = conn.Close()
	})
	client := httpx.NewClient(httpx.Options{Read: 200 * time.Millisecond})
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+address, bytes.NewReader(make([]byte, 64<<20)))
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Do(req)
	if fault.KindOf(httpx.Classify(err)) != "WriteTimeout" || !httpx.IsTimeout(err) || httpx.NotSent(err) {
		t.Fatalf("%v", err)
	}
}

func TestFailuresAreClassifiedByPhase(t *testing.T) {
	closed := listen(t, func(net.Conn) {})
	refused, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	refusedAddress := refused.Addr().String()
	_ = refused.Close()
	cut := listen(t, func(conn net.Conn) {
		_, _ = http.ReadRequest(bufio.NewReader(conn))
		_ = conn.Close()
	})
	short := listen(t, func(conn net.Conn) {
		_, _ = http.ReadRequest(bufio.NewReader(conn))
		_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: 10\r\n\r\nabc")
		_ = conn.Close()
	})
	garbage := listen(t, func(conn net.Conn) {
		_, _ = http.ReadRequest(bufio.NewReader(conn))
		_, _ = io.WriteString(conn, "garbage\r\n\r\n")
		_ = conn.Close()
	})
	corrupt := listen(t, func(conn net.Conn) {
		_, _ = http.ReadRequest(bufio.NewReader(conn))
		_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Encoding: gzip\r\nContent-Length: 3\r\n\r\nabc")
		_ = conn.Close()
	})
	redirecting := testkit.Server(t, http.RedirectHandler("http://"+refusedAddress, http.StatusFound))
	secure := httptest.NewUnstartedServer(http.NotFoundHandler())
	secure.Config.ErrorLog = log.New(io.Discard, "", 0)
	secure.TLS = &tls.Config{}
	secure.StartTLS()
	t.Cleanup(secure.Close)
	for name, c := range map[string]struct {
		address string
		kind    string
		notSent bool
	}{
		"refused":           {"http://" + refusedAddress, "ConnectError", true},
		"certificate":       {secure.URL, "ConnectError", true},
		"handshake timeout": {"https://" + closed, "ConnectTimeout", true},
		"blocked name":      {"http://offline-boundary.invalid/", "ConnectError", true},
		"blocked address":   {"http://203.0.113.10/", "ConnectError", true},
		"scheme":            {"gopher://127.0.0.1/", "UnsupportedProtocol", true},
		"cut":               {"http://" + cut, "RemoteProtocolError", false},
		"short":             {"http://" + short, "RemoteProtocolError", false},
		"garbage":           {"http://" + garbage, "RemoteProtocolError", false},
		"corrupt body":      {"http://" + corrupt, "DecodingError", false},
		"second hop":        {redirecting.URL, "ConnectError", false},
	} {
		connect := 10 * time.Second
		if c.kind == "ConnectTimeout" {
			connect = 200 * time.Millisecond
		}
		client := httpx.NewClient(httpx.Options{Connect: connect, Read: 10 * time.Second, MaxRedirects: 5})
		resp, err := get(t, client, c.address)
		if err == nil {
			_, err = httpx.ReadLimited(resp, 100)
		}
		if err == nil || fault.KindOf(httpx.Classify(err)) != c.kind || httpx.NotSent(err) != c.notSent {
			t.Errorf("%s: %s, not sent %v: %v", name, fault.KindOf(httpx.Classify(err)), httpx.NotSent(err), err)
		}
	}
}

func TestTheDeadlineAndCancellationOfTheCallerKeepTheirNames(t *testing.T) {
	release := make(chan struct{})
	server := testkit.Server(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	t.Cleanup(func() { close(release) })
	client := httpx.NewClient(httpx.Options{Read: time.Minute})
	short, stop := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer stop()
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	for want, ctx := range map[string]context.Context{"TimeoutError": short, "CancelledError": cancelled} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, err = client.Do(req)
		if fault.KindOf(httpx.Classify(err)) != want {
			t.Errorf("%s: %v", want, err)
		}
	}
	if httpx.Classify(nil) != nil || httpx.StripURL(nil) != nil || httpx.NotSent(nil) {
		t.Error("nil is not an error")
	}
}

func TestRequestTraceReportsWhetherBytesMayHaveLeft(t *testing.T) {
	server := testkit.Server(t, http.NotFoundHandler())
	for address, want := range map[string]bool{server.URL: true, "http://203.0.113.10/": false} {
		ctx, wrote := httpx.WithRequestTrace(t.Context())
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, strings.NewReader("x"))
		if err != nil {
			t.Fatal(err)
		}
		if resp, err := httpx.NewClient(httpx.Options{}).Do(req); err == nil {
			_ = resp.Body.Close()
		}
		if wrote() != want {
			t.Errorf("%s: %v", address, wrote())
		}
	}
}

func TestErrorsLoseTheirAddresses(t *testing.T) {
	const secret = "https://api.telegram.org/bot123:TOKEN/sendMessage"
	inner := fault.Wrap(fault.ReadTimeout, nil, "slow")
	for name, err := range map[string]error{
		"url error": &url.Error{Op: "Post", URL: secret, Err: inner},
		"wrapped":   fmt.Errorf("send: %w", &url.Error{Op: "Post", URL: secret, Err: inner}),
		"text":      fmt.Errorf("no answer from %s: %w", secret, inner),
	} {
		for _, clean := range []error{httpx.StripURL(err), httpx.Classify(err)} {
			if strings.Contains(clean.Error(), "TOKEN") || !strings.Contains(clean.Error(), "slow") ||
				fault.KindOf(clean) != "ReadTimeout" || !errors.Is(clean, inner) {
				t.Errorf("%s: %v", name, clean)
			}
		}
		var exposed *url.Error
		if errors.As(httpx.StripURL(err), &exposed) && name == "url error" {
			t.Errorf("%s still exposes %v", name, exposed)
		}
	}
	address, err := url.Parse(secret)
	if err != nil {
		t.Fatal(err)
	}
	status := httpx.NewStatusError(&http.Response{StatusCode: 403, Status: "403 Forbidden", Request: &http.Request{URL: address}}, []byte("b"))
	var clean *httpx.StatusError
	if !errors.As(httpx.StripURL(status), &clean) || clean.URL != "" || strings.Contains(clean.Error(), "TOKEN") || clean.Status != 403 {
		t.Fatalf("%+v", clean)
	}
	if status.URL != secret {
		t.Fatal("the original error was changed")
	}
}

func TestProxyVariablesAreIgnoredUnlessRequested(t *testing.T) {
	proxied := 0
	proxy := testkit.Server(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { proxied++ }))
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("NO_PROXY", "")
	if _, err := get(t, httpx.NewClient(httpx.Options{}), "http://203.0.113.10/"); err == nil || proxied != 0 {
		t.Fatalf("%v, %d proxied requests", err, proxied)
	}
	resp, err := get(t, httpx.NewClient(httpx.Options{UseProxyEnv: true}), "http://203.0.113.10/")
	if err != nil || proxied != 1 {
		t.Fatalf("%v, %d proxied requests", err, proxied)
	}
	_ = resp.Body.Close()
}

func TestACustomTransportKeepsHeadersAndDecoding(t *testing.T) {
	client := httpx.NewClient(httpx.Options{UserAgent: "tank", Transport: testkit.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.UserAgent() != "tank" {
			t.Errorf("user agent %q", req.UserAgent())
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Encoding": {"gzip"}},
			Body: io.NopCloser(bytes.NewReader(packed(t, "gzip", "ok"))), Request: req}, nil
	})})
	resp, err := get(t, client, "https://example.org/")
	if err != nil {
		t.Fatal(err)
	}
	if body, err := httpx.ReadLimited(resp, 10); err != nil || string(body) != "ok" {
		t.Fatalf("%q %v", body, err)
	}
}

func TestFamiliesFollowTheClassesOfHttpx(t *testing.T) {
	for _, c := range []struct {
		kind                              fault.Kind
		timeout, transport, request, http bool
	}{
		{fault.ConnectTimeout, true, true, true, true},
		{fault.ReadTimeout, true, true, true, true},
		{fault.WriteTimeout, true, true, true, true},
		{fault.ConnectError, false, true, true, true},
		{fault.ReadError, false, true, true, true},
		{fault.WriteError, false, true, true, true},
		{fault.RemoteProtocolError, false, true, true, true},
		{fault.UnsupportedProtocol, false, true, true, true},
		{fault.TransportError, false, true, true, true},
		{"CaptureRateLimited", false, true, true, true},
		{fault.TooManyRedirects, false, false, true, true},
		{fault.DecodingError, false, false, true, true},
		{fault.HTTPStatusError, false, false, false, true},
		{fault.TimeoutError, false, false, false, false},
		{fault.CancelledError, false, false, false, false},
		{fault.ValueError, false, false, false, false},
	} {
		err := fault.Wrap(c.kind, nil, "text")
		got := []bool{httpx.IsTimeout(err), httpx.IsTransport(err), httpx.IsRequestError(err), httpx.IsHTTPError(err)}
		if !slices.Equal(got, []bool{c.timeout, c.transport, c.request, c.http}) {
			t.Errorf("%s: %v", c.kind, got)
		}
	}
	for op, kind := range map[string]string{"read": "ReadError", "write": "WriteError"} {
		if got := fault.KindOf(httpx.Classify(&net.OpError{Op: op, Err: syscall.ECONNRESET})); got != kind {
			t.Errorf("%s: %s", op, got)
		}
	}
	if httpx.IsTimeout(nil) || httpx.IsHTTPError(nil) {
		t.Error("nil is not an error")
	}
}
