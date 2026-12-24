package codexgw

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

func arguments(fn func(args []any) (any, error)) func(golden.Case) (any, error) {
	return func(c golden.Case) (any, error) {
		args, err := golden.Args(c)
		if err != nil {
			return nil, err
		}
		return fn(args)
	}
}

func TestParity_functions(t *testing.T) {
	loadable := func(t *testing.T, args []any) *Gateway {
		key := ""
		if len(args) > 1 {
			key, _ = args[1].(string)
		}
		return newRig(t, string(args[0].([]byte)), key, nil).gateway
	}
	golden.Run(t, "testdata/golden/functions.jsonl.gz", map[string]func(golden.Case) (any, error){
		"translate": arguments(func(args []any) (any, error) {
			body, err := record.DecodeOrdered([]byte(args[0].(string)))
			if err != nil {
				return nil, err
			}
			translated, err := translate(body.(record.Object))
			if err != nil {
				return nil, err
			}
			text, err := record.Dumps(translated, record.Style{Compact: true})
			return string(text), err
		}),
		"redact": arguments(func(args []any) (any, error) {
			secrets := &secretSet{}
			for _, secret := range args[0].([]any) {
				if err := secrets.remember(secret); err != nil {
					return nil, err
				}
			}
			r := redactor{secrets: secrets}
			out := []any{}
			for _, chunk := range args[1].([]any) {
				out = append(out, r.feed(chunk.([]byte), false))
			}
			return append(out, r.feed(nil, true)), nil
		}),
		"token_claims": arguments(func(args []any) (any, error) {
			_, err := claims(args[0].(string))
			return nil, err
		}),
		"credentials": arguments(func(args []any) (any, error) {
			g := loadable(t, args)
			loaded, err := g.load()
			if err != nil {
				return nil, err
			}
			secrets := []any{}
			for _, secret := range slices.SortedFunc(slices.Values(g.secrets.list()), bytes.Compare) {
				secrets = append(secrets, secret)
			}
			var refresh any
			if loaded.refresh != "" {
				refresh = loaded.refresh
			}
			return record.Record{
				"access": loaded.access, "refresh": refresh, "account": loaded.account,
				"needs_refresh": loaded.needsRefresh(g.clock.Now()), "secrets": secrets,
			}, nil
		}),
		"preflight": func(c golden.Case) (any, error) {
			args, err := golden.Args(c)
			if err != nil {
				return nil, err
			}
			if args[1] == nil || args[1] == "" {
				return nil, errKeyMissing
			}
			return nil, loadable(t, args).Preflight(t.Context())
		},
	}, golden.CompareOptions{})
}

type script struct {
	t       *testing.T
	rig     *rig
	answers map[string][]any
	seen    []any
}

func (s *script) RoundTrip(req *http.Request) (*http.Response, error) {
	kind := "upstream"
	if req.URL.String() == tokenURL {
		kind = "token"
	}
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	s.seen = append(s.seen, record.Record{"url": req.URL.String(), "headers": sentHeaders(req), "body": body})
	if len(s.answers[kind]) == 0 {
		s.t.Errorf("unexpected %s request", kind)
		return nil, fault.Runtime("no answer is left")
	}
	answer := s.answers[kind][0].(record.Record)
	s.answers[kind] = s.answers[kind][1:]
	if text, ok := answer["auth"].(string); ok {
		s.rig.write(text)
	}
	if kind, ok := answer["raise"].(string); ok {
		return nil, failure(kind)
	}
	header := http.Header{}
	if pairs, ok := answer["headers"].([]any); ok {
		setHeaders(header, pairs)
	}
	status, _ := answer["status"].(json.Number).Int64()
	stream := &chunkReader{chunks: slices.Clone(answer["chunks"].([]any))}
	if kind, ok := answer["failure"].(string); ok {
		stream.end = failure(kind)
	}
	return &http.Response{StatusCode: int(status), Header: header, Body: stream}, nil
}

func failure(kind string) error {
	return fault.Wrap(fault.Kind(kind), nil, "FAKE-refresh FAKE-secret-exception")
}

func sentHeaders(req *http.Request) []any {
	pairs := []string{"host\x00" + req.URL.Host, "content-length\x00" + strconv.FormatInt(req.ContentLength, 10)}
	for name, values := range req.Header {
		for _, value := range values {
			pairs = append(pairs, strings.ToLower(name)+"\x00"+value)
		}
	}
	return split(pairs)
}

func split(pairs []string) []any {
	slices.Sort(pairs)
	out := []any{}
	for _, pair := range pairs {
		name, value, _ := strings.Cut(pair, "\x00")
		out = append(out, []any{name, value})
	}
	return out
}

func setHeaders(header http.Header, pairs []any) {
	for _, pair := range pairs {
		header.Add(pair.([]any)[0].(string), pair.([]any)[1].(string))
	}
}

func receivedHeaders(header http.Header) []any {
	pairs := []string{}
	for name, values := range header {
		switch lower := strings.ToLower(name); lower {
		case "date", "server", "content-length", "transfer-encoding", "connection":
		default:
			pairs = append(pairs, lower+"\x00"+strings.Join(values, ", "))
		}
	}
	return split(pairs)
}

func exchange(t *testing.T, args record.Record, inProcess bool) (any, error) {
	s := &script{t: t, answers: map[string][]any{
		"upstream": args["upstream"].([]any), "token": args["token"].([]any),
	}}
	r := newRig(t, args["auth"].(string), args["key"].(string), s)
	s.rig = r
	if err := r.gateway.Preflight(t.Context()); err != nil {
		return nil, err
	}
	address, client := "http://in-process", &http.Client{Transport: r.gateway.RoundTripper()}
	if !inProcess {
		server := httptest.NewServer(http.HandlerFunc(r.gateway.serve))
		defer server.Close()
		address, client = server.URL, server.Client()
	}
	replies := []any{}
	for _, value := range args["steps"].([]any) {
		step := value.(record.Record)
		if text, ok := step["auth"].(string); ok {
			r.write(text)
		}
		if step["auth_removed"] == true {
			if err := os.Remove(r.path); err != nil {
				return nil, err
			}
		}
		method, path := http.MethodPost, route
		if given, ok := step["method"].(string); ok {
			method = given
		}
		if given, ok := step["path"].(string); ok {
			path = given
		}
		req, err := http.NewRequestWithContext(t.Context(), method, address+path, bytes.NewReader(step["body"].([]byte)))
		if err != nil {
			return nil, err
		}
		setHeaders(req.Header, step["headers"].([]any))
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, err
		}
		if err := resp.Body.Close(); err != nil {
			return nil, err
		}
		replies = append(replies, record.Record{
			"status": resp.StatusCode, "headers": receivedHeaders(resp.Header), "body": body,
		})
	}
	var stored any
	if text, err := os.ReadFile(r.path); err == nil {
		stored = string(text)
	}
	seen := s.seen
	if seen == nil {
		seen = []any{}
	}
	return record.Record{
		"replies": replies, "seen": seen, "auth": stored, "log": r.log.lines(), "refreshes": r.gateway.refreshes,
	}, nil
}

func TestParity_exchange(t *testing.T) {
	golden.Run(t, "testdata/golden/exchanges.jsonl.gz", map[string]func(golden.Case) (any, error){
		"exchange": func(c golden.Case) (any, error) {
			value, err := golden.Decode(c.Args)
			if err != nil {
				return nil, err
			}
			return exchange(t, value.(record.Record), false)
		},
	}, golden.CompareOptions{})
}

func TestParity_exchangeInProcess(t *testing.T) {
	for _, c := range golden.Load(t, "testdata/golden/exchanges.jsonl.gz") {
		if strings.HasPrefix(c.Name, "key ") || strings.HasPrefix(c.Name, "other path") {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			value, err := golden.Decode(c.Args)
			if err != nil {
				t.Fatal(err)
			}
			got, err := exchange(t, value.(record.Record), true)
			if err != nil {
				t.Fatal(err)
			}
			if problem := golden.Diff(c.Out, got, golden.CompareOptions{}); problem != "" {
				t.Error(problem)
			}
		})
	}
}

type chunkReader struct {
	chunks []any
	end    error
	closed bool
}

func (c *chunkReader) Read(p []byte) (int, error) {
	if c.closed {
		return 0, fmt.Errorf("read after close")
	}
	for len(c.chunks) > 0 {
		chunk := c.chunks[0].([]byte)
		if len(chunk) == 0 {
			c.chunks = c.chunks[1:]
			continue
		}
		n := copy(p, chunk)
		if c.chunks[0] = chunk[n:]; n == len(chunk) {
			c.chunks = c.chunks[1:]
		}
		return n, nil
	}
	if c.end != nil {
		return 0, c.end
	}
	return 0, io.EOF
}

func (c *chunkReader) Close() error {
	c.closed = true
	return nil
}
