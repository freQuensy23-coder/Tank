package codexgw

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino-ext/components/model/agenticopenai"
	"github.com/cloudwego/eino/schema"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const created = "event: response.created\ndata: {\"type\":\"response.created\"}\n\n"

type served struct {
	*rig
	address string
	stop    func() error
}

func start(t *testing.T, r *rig) *served {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	addresses, ended := make(chan net.Addr, 1), make(chan error, 1)
	r.gateway.listening = func(address net.Addr) { addresses <- address }
	go func() { ended <- r.gateway.Run(ctx) }()
	s := &served{rig: r}
	s.stop = func() error {
		cancel()
		err := <-ended
		ended <- err
		return err
	}
	t.Cleanup(func() { _ = s.stop() })
	select {
	case address := <-addresses:
		s.address = address.String()
	case err := <-ended:
		t.Fatalf("Run ended: %v", err)
	}
	return s
}

func (s *served) stopping() <-chan error {
	s.t.Helper()
	stopped := make(chan error, 1)
	go func() { stopped <- s.stop() }()
	testkit.Eventually(s.t, 5*time.Second, func() bool {
		conn, err := (&net.Dialer{}).DialContext(s.t.Context(), "tcp", s.address)
		if err == nil {
			_ = conn.Close()
		}
		return err != nil
	})
	return stopped
}

func (s *served) post(ctx context.Context, key string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+s.address+route, strings.NewReader(question))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	return client.Do(req)
}

func untouched(t *testing.T) http.RoundTripper {
	return testkit.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		t.Errorf("unexpected request to %s", req.URL.Host)
		return nil, fault.Runtime("unexpected")
	})
}

func TestPort_test_auth_rejected_before_unfinished_request_body(t *testing.T) {
	s := start(t, newRig(t, authFile(fakeJWT(farExpiry)), testKey, untouched(t)))
	if err := os.Remove(s.path); err != nil {
		t.Fatal(err)
	}
	for _, supplied := range []string{"Bearer WRONG", "Bearer \xff"} {
		for _, announced := range []string{"Content-Length: 10", "Content-Length: 999999", "Transfer-Encoding: chunked"} {
			conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", s.address)
			if err != nil {
				t.Fatal(err)
			}
			_, err = fmt.Fprintf(conn, "POST /v1/responses HTTP/1.1\r\nHost: localhost\r\n%s\r\nAuthorization: %s\r\n\r\n", announced, supplied)
			if err != nil {
				t.Fatal(err)
			}
			if err := conn.SetReadDeadline(clock.System{}.Now().Add(5 * time.Second)); err != nil {
				t.Fatal(err)
			}
			line, err := bufio.NewReader(conn).ReadString('\n')
			if err != nil || !strings.HasPrefix(line, "HTTP/1.1 401") {
				t.Errorf("%s: %q, %v", announced, line, err)
			}
			_ = conn.Close()
		}
	}
	if lines := s.log.lines(); len(lines) > 0 {
		t.Errorf("log %v", lines)
	}
}

type blockingBody struct {
	first  io.Reader
	ctx    context.Context
	closed chan struct{}
}

func (b *blockingBody) Read(p []byte) (int, error) {
	if n, err := b.first.Read(p); err == nil {
		return n, nil
	}
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}

func (b *blockingBody) Close() error {
	close(b.closed)
	return nil
}

func TestPort_test_stream_is_incremental_and_downstream_disconnect_closes_upstream(t *testing.T) {
	var upstream *blockingBody
	transport := testkit.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		upstream = &blockingBody{first: strings.NewReader(created), ctx: req.Context(), closed: make(chan struct{})}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: upstream}, nil
	})
	s := start(t, newRig(t, authFile(fakeJWT(farExpiry)), testKey, transport))
	ways := map[string]func(context.Context) (*http.Response, error){
		"listener": func(ctx context.Context) (*http.Response, error) { return s.post(ctx, testKey) },
		"in process": func(ctx context.Context) (*http.Response, error) {
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://in-process/v1/responses", strings.NewReader(question))
			if err != nil {
				return nil, err
			}
			return (&http.Client{Transport: s.gateway.RoundTripper()}).Do(req)
		},
	}
	for name, open := range ways {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			resp, err := open(ctx)
			if err != nil {
				t.Fatal(err)
			}
			first := make([]byte, len(created))
			if _, err := io.ReadFull(resp.Body, first); err != nil || string(first) != created {
				t.Fatalf("%q, %v", first, err)
			}
			cancel()
			_ = resp.Body.Close()
			select {
			case <-upstream.closed:
			case <-testkit.Context(t).Done():
				t.Fatal("the upstream response stayed open")
			}
		})
	}
}

func loopback(t *testing.T, talk func(net.Conn, *bufio.Reader)) http.RoundTripper {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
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
			talk(conn, bufio.NewReader(conn))
			_ = conn.Close()
		}
	}()
	direct := &http.Transport{DisableCompression: true}
	t.Cleanup(direct.CloseIdleConnections)
	return testkit.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		routed := req.Clone(req.Context())
		routed.Host = req.URL.Host
		routed.URL.Scheme, routed.URL.Host = "http", listener.Addr().String()
		return direct.RoundTrip(routed)
	})
}

func readHead(reader *bufio.Reader) []string {
	var lines []string
	var length int64
	for {
		line, err := reader.ReadString('\n')
		if err != nil || line == "\r\n" {
			_, _ = io.CopyN(io.Discard, reader, length)
			return lines
		}
		_, _ = fmt.Sscanf(line, "Content-Length: %d", &length)
		lines = append(lines, strings.TrimSuffix(line, "\r\n"))
	}
}

func TestExactHeadersOnTheWire(t *testing.T) {
	heads := make(chan []string, 2)
	next := fakeJWT(nextExpiry)
	transport := loopback(t, func(conn net.Conn, reader *bufio.Reader) {
		head := readHead(reader)
		heads <- head
		body := `{}`
		if strings.Contains(head[0], "/oauth/token") {
			body = `{"access_token":"` + next + `"}`
		}
		_, _ = fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nConnection: close\r\nContent-Length: %d\r\n\r\n%s", len(body), body)
	})
	r := newRig(t, authFile(fakeJWT(pastExpiry)), "", transport)
	if status, text := r.ask(t.Context(), question); status != http.StatusOK {
		t.Fatalf("reply %d %s", status, text)
	}
	for _, want := range [][]string{
		{"POST /oauth/token HTTP/1.1", "Host: auth.openai.com", "Content-Type: application/json"},
		{
			"POST /backend-api/codex/responses HTTP/1.1", "Host: chatgpt.com", "Authorization: Bearer " + next,
			"ChatGPT-Account-ID: FAKE-account", "Content-Type: application/json", "Accept: text/event-stream",
			"User-Agent: tank-codex-gateway/0.1", "originator: codex_cli_rs",
		},
	} {
		head := slices.DeleteFunc(<-heads, func(line string) bool { return strings.HasPrefix(line, "Content-Length: ") })
		slices.Sort(head)
		slices.Sort(want)
		if !slices.Equal(head, want) {
			t.Errorf("sent %q, want %q", head, want)
		}
	}
}

func TestBrokenConnectionIsVisibleInTheStream(t *testing.T) {
	transport := loopback(t, func(conn net.Conn, reader *bufio.Reader) {
		readHead(reader)
		_, _ = fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n%x\r\n%s\r\n", len(created), created)
	})
	r := newRig(t, authFile(fakeJWT(farExpiry)), "", transport)
	status, text := r.ask(t.Context(), question)
	if status != http.StatusOK || text != created+interrupted {
		t.Errorf("reply %d %q", status, text)
	}
	if !strings.Contains(r.log.all(), "Codex upstream stream interrupted: RemoteProtocolError") {
		t.Errorf("log %s", r.log.all())
	}
}

func TestPort_test_run_start_close_without_provider_traffic(t *testing.T) {
	s := start(t, newRig(t, authFile(fakeJWT(farExpiry)), testKey, untouched(t)))
	if err := s.stop(); err != nil {
		t.Fatal(err)
	}
	if conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", s.address); err == nil {
		_ = conn.Close()
		t.Error("the port is still open")
	}
}

func TestPort_test_supervisor_reload_rebinds_actual_gateway_and_shutdown_closes_port(t *testing.T) {
	first := start(t, newRig(t, authFile(fakeJWT(farExpiry)), "AUDIT_OLD_INTERNAL", untouched(t)))
	second := newRig(t, authFile(fakeJWT(farExpiry)), "AUDIT_NEW_INTERNAL", untouched(t))
	second.gateway.address = first.address
	if err := second.gateway.Run(t.Context()); err == nil {
		t.Error("two gateways share a port")
	}
	if err := first.stop(); err != nil {
		t.Fatal(err)
	}
	s := start(t, second)
	if s.address != first.address {
		t.Errorf("address %s, want %s", s.address, first.address)
	}
	resp, err := s.post(t.Context(), "AUDIT_OLD_INTERNAL")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status %d", resp.StatusCode)
	}
}

func TestRunningRequestEndsBeforeTheListener(t *testing.T) {
	asked, finish := make(chan struct{}), make(chan struct{})
	s := start(t, newRig(t, authFile(fakeJWT(farExpiry)), testKey, testkit.RoundTripFunc(func(*http.Request) (*http.Response, error) {
		close(asked)
		<-finish
		return respondWith(http.StatusOK, `{"id":"late"}`), nil
	})))
	answered := make(chan string, 1)
	go func() {
		resp, err := s.post(t.Context(), testKey)
		if err != nil {
			answered <- err.Error()
			return
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		answered <- string(raw)
	}()
	<-asked
	stopped := s.stopping()
	close(finish)
	if text := <-answered; text != `{"id":"late"}` {
		t.Errorf("answer %s", text)
	}
	if err := <-stopped; err != nil {
		t.Error(err)
	}
}

func TestNoListenerWithoutAKey(t *testing.T) {
	r := newRig(t, authFile(fakeJWT(farExpiry)), "", untouched(t))
	r.gateway.listening = func(net.Addr) { t.Error("a listener was opened") }
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if err := r.gateway.Run(ctx); err != nil {
		t.Error(err)
	}
	if r.gateway.authorized([]string{"Bearer "}) {
		t.Error("an empty key is accepted")
	}
}

func TestRunNeedsReadableCredentials(t *testing.T) {
	r := newRig(t, `{}`, testKey, untouched(t))
	if err := r.gateway.Run(t.Context()); err == nil || err.Error() != "codex_auth_invalid" {
		t.Errorf("error %v", err)
	}
}

type brokenClose struct{ io.Reader }

func (brokenClose) Close() error { return errors.New("FAKE-refresh provider close failed") }

func TestPort_test_upstream_close_exception_cannot_print_oauth_credentials(t *testing.T) {
	completed := "data: {\"type\":\"response.completed\",\"response\":{}}\n\n"
	r := newRig(t, authFile(fakeJWT(farExpiry)), "", testkit.RoundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: brokenClose{strings.NewReader(completed)}}, nil
	}))
	status, text := r.ask(t.Context(), strings.Replace(question, "true", "false", 1))
	if status != http.StatusOK || text != "{}" {
		t.Errorf("reply %d %s", status, text)
	}
	if log := r.log.all(); !strings.Contains(log, "Codex upstream response cleanup failed") || strings.Contains(log, "FAKE") {
		t.Errorf("log %s", log)
	}
}

func TestPanicBecomesAGatewayFailure(t *testing.T) {
	r := newRig(t, authFile(fakeJWT(farExpiry)), "", testkit.RoundTripFunc(func(*http.Request) (*http.Response, error) {
		panic("FAKE-refresh")
	}))
	status, text := r.ask(t.Context(), question)
	if status != http.StatusBadGateway || !strings.Contains(text, `"codex_gateway_failed"`) {
		t.Errorf("reply %d %s", status, text)
	}
	if log := r.log.all(); !strings.Contains(log, "site=gateway_test.go:") || strings.Contains(log, "FAKE") {
		t.Errorf("log %s", log)
	}
}

func TestTooLargeRequest(t *testing.T) {
	r := newRig(t, authFile(fakeJWT(farExpiry)), "", untouched(t))
	status, text := r.ask(t.Context(), strings.Repeat(" ", maxRequestBytes+1))
	if status != http.StatusBadGateway || !strings.Contains(text, `"codex_gateway_failed"`) {
		t.Errorf("reply %d %s", status, text)
	}
	if status, _ := r.ask(t.Context(), strings.Repeat(" ", maxRequestBytes)); status != http.StatusBadRequest {
		t.Errorf("status %d at the limit", status)
	}
}

func TestTokensOfALaterRefreshAreHiddenInAnOpenStream(t *testing.T) {
	r := newRig(t, authFile(fakeJWT(farExpiry)), "", nil)
	reader, writer := io.Pipe()
	body := r.gateway.stream(t.Context(), reader)
	go func() {
		_, _ = writer.Write([]byte("one"))
		_ = r.gateway.secrets.remember("FAKE-later")
		_, _ = writer.Write([]byte(" FAKE-later two"))
		_ = writer.Close()
	}()
	raw, err := io.ReadAll(body)
	if err != nil || string(raw) != "one [REDACTED] two" {
		t.Errorf("%q, %v", raw, err)
	}
}

func TestLineSeparatorInsideAnAnswerIsText(t *testing.T) {
	r := newRig(t, authFile(fakeJWT(farExpiry)), "", testkit.RoundTripFunc(func(*http.Request) (*http.Response, error) {
		return respondWith(http.StatusOK, "data: {\"type\":\"response.completed\",\"response\":{\"a\":\"x\u2028y\"}}\n\n"), nil
	}))
	status, text := r.ask(t.Context(), strings.Replace(question, "true", "false", 1))
	if status != http.StatusOK || text != `{"a": "x\u2028y"}` {
		t.Errorf("reply %d %s", status, text)
	}
}

func TestNewNeedsItsParts(t *testing.T) {
	if _, err := New(Deps{}); fault.KindOf(err) != string(fault.ConfigurationError) {
		t.Errorf("error %v", err)
	}
}

func TestEinoResponsesModelThroughTheRoundTripper(t *testing.T) {
	var sent map[string]any
	answer := `{"type":"response.completed","response":{"id":"resp_FAKE","object":"response","status":"completed","model":"gpt-6.1-sol",` +
		`"output":[{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"hello","annotations":[]}]}],` +
		`"usage":{"input_tokens":3,"output_tokens":1,"total_tokens":4}}}`
	r := newRig(t, authFile(fakeJWT(farExpiry)), "", testkit.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if err := json.NewDecoder(req.Body).Decode(&sent); err != nil {
			return nil, err
		}
		if got := req.Header.Get("Authorization"); got != "Bearer "+fakeJWT(farExpiry) {
			t.Errorf("authorization %q", got)
		}
		return respondWith(http.StatusOK, "data: "+answer+"\n\n"), nil
	}))
	retries, store := 0, false
	model, err := agenticopenai.NewResponsesModel(t.Context(), &agenticopenai.ResponsesConfig{
		BaseURL: "http://codex/v1", APIKey: "unused", Model: "gpt-6.1-sol", MaxRetries: &retries, Store: &store,
		HTTPClient: &http.Client{Transport: r.gateway.RoundTripper()},
	})
	if err != nil {
		t.Fatal(err)
	}
	message, err := model.Generate(t.Context(), []*schema.AgenticMessage{
		schema.SystemAgenticMessage("rules"), schema.UserAgenticMessage("hi"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(message.ContentBlocks) != 1 || message.ContentBlocks[0].AssistantGenText.Text != "hello" {
		t.Errorf("message %v", message)
	}
	if sent["instructions"] != "rules" || sent["stream"] != true || sent["store"] != false {
		t.Errorf("sent %v", sent)
	}
}

func TestOpenStreamIsCutWhenTheGraceEnds(t *testing.T) {
	var upstream *blockingBody
	s := start(t, newRig(t, authFile(fakeJWT(farExpiry)), testKey, testkit.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		upstream = &blockingBody{first: strings.NewReader(created), ctx: req.Context(), closed: make(chan struct{})}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: upstream}, nil
	})))
	s.gateway.shutdownGrace = 30 * time.Millisecond
	resp, err := s.post(t.Context(), testKey)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if _, err := io.ReadFull(resp.Body, make([]byte, len(created))); err != nil {
		t.Fatal(err)
	}
	if err := s.stop(); err != nil {
		t.Error(err)
	}
	select {
	case <-upstream.closed:
	default:
		t.Error("Run ended before its request")
	}
	if rest, err := io.ReadAll(resp.Body); err == nil {
		t.Errorf("the cut stream looks complete: %q", rest)
	}
	if lines := s.log.all(); strings.Contains(lines, "interrupted") {
		t.Errorf("log %s", lines)
	}
}

type closingBody struct {
	reading chan struct{}
	closed  chan struct{}
}

func (b closingBody) Read([]byte) (int, error) {
	close(b.reading)
	<-b.closed
	return 0, http.ErrBodyReadAfterClose
}

func (b closingBody) Close() error {
	close(b.closed)
	return nil
}

func TestClosingAStreamDuringAReadIsNotAnInterruption(t *testing.T) {
	r := newRig(t, authFile(fakeJWT(farExpiry)), "", nil)
	upstream := closingBody{reading: make(chan struct{}), closed: make(chan struct{})}
	body := r.gateway.stream(t.Context(), upstream)
	go func() {
		<-upstream.reading
		_ = body.Close()
	}()
	raw, err := io.ReadAll(body)
	if len(raw) > 0 || !errors.Is(err, http.ErrBodyReadAfterClose) {
		t.Errorf("%q, %v", raw, err)
	}
	if lines := r.log.lines(); len(lines) > 0 {
		t.Errorf("log %v", lines)
	}
}
