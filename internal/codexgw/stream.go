package codexgw

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	chunkBytes  = 32 * 1024
	interrupted = "event: error\n" +
		`data: {"type":"error","code":"codex_stream_interrupted","message":"Codex stream interrupted"}` + "\n\n"
)

var busy = []string{"rate_limit_exceeded", "server_error", "server_is_overloaded", "slow_down"}

type streamBody struct {
	ctx      context.Context
	gateway  *Gateway
	upstream io.ReadCloser
	redactor redactor
	chunk    []byte
	ready    []byte
	end      error
	close    sync.Once
	closed   atomic.Bool
}

func (g *Gateway) stream(ctx context.Context, upstream io.ReadCloser) io.ReadCloser {
	return &streamBody{
		ctx: ctx, gateway: g, upstream: upstream, redactor: redactor{secrets: g.secrets}, chunk: make([]byte, chunkBytes),
	}
}

func (s *streamBody) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for len(s.ready) == 0 {
		if s.end != nil {
			return 0, s.end
		}
		s.fill()
	}
	n := copy(p, s.ready)
	s.ready = s.ready[n:]
	return n, nil
}

func (s *streamBody) fill() {
	n, err := s.upstream.Read(s.chunk)
	if n > 0 {
		s.ready = s.redactor.feed(s.chunk[:n], false)
	}
	switch {
	case err == nil:
		return
	case errors.Is(err, io.EOF):
		s.ready = append(s.ready, s.redactor.feed(nil, true)...)
		s.end = io.EOF
	case s.ctx.Err() != nil:
		s.end = s.ctx.Err()
	case s.closed.Load():
		s.end = http.ErrBodyReadAfterClose
	default:
		err = httpx.Classify(err)
		if httpx.IsHTTPError(err) {
			s.gateway.warn("Codex upstream stream interrupted: %s", fault.KindOf(err))
		} else {
			s.gateway.warn("Codex gateway failed: %s", fault.KindOf(err))
		}
		s.ready = append(s.ready, interrupted...)
		s.end = io.EOF
	}
	_ = s.Close()
}

func (s *streamBody) Close() error {
	s.closed.Store(true)
	s.close.Do(func() { s.gateway.closeBody(s.upstream) })
	return nil
}

type collector struct {
	redactor redactor
	partial  []byte
	pending  string
	isJSON   bool
	isSSE    bool
}

func (g *Gateway) collect(upstream io.Reader, header http.Header) (*reply, error) {
	c := collector{redactor: redactor{secrets: g.secrets}}
	chunk := make([]byte, chunkBytes)
	for {
		n, err := upstream.Read(chunk)
		if n > 0 {
			if response, invalid := c.feed(chunk[:n]); response != nil || invalid != nil {
				return collected(response, header, invalid)
			}
		}
		if errors.Is(err, io.EOF) {
			response, invalid := c.finish()
			return collected(response, header, invalid)
		}
		if err != nil {
			return nil, httpx.Classify(err)
		}
	}
}

func collected(response record.Object, header http.Header, err error) (*reply, error) {
	if err != nil {
		return nil, err
	}
	body, err := record.Dumps(response, documentStyle)
	if err != nil {
		return nil, err
	}
	header.Set("Content-Type", jsonType)
	return fixed(http.StatusOK, header, body), nil
}

func (c *collector) feed(chunk []byte) (record.Object, error) {
	if err := c.decode(c.redactor.feed(chunk, false), false); err != nil {
		return nil, err
	}
	if !c.isJSON && !c.isSSE {
		if start := pytext.LStrip(c.pending); start != "" {
			c.isJSON = start[0] == '{'
			c.isSSE = !c.isJSON
		}
	}
	if c.isJSON {
		return nil, nil
	}
	c.pending = strings.ReplaceAll(c.pending, "\r\n", "\n")
	for {
		frame, rest, found := strings.Cut(c.pending, "\n\n")
		if !found {
			return nil, nil
		}
		c.pending = rest
		if response, err := terminal(frame); response != nil || err != nil {
			return response, err
		}
	}
}

func (c *collector) finish() (record.Object, error) {
	if !c.isJSON {
		return nil, errStreamCut
	}
	if err := c.decode(c.redactor.feed(nil, true), true); err != nil {
		return nil, err
	}
	value, err := decodeText([]byte(c.pending))
	if err != nil && !fault.IsRefusal(err) {
		return nil, err
	}
	response, ok := value.(record.Object)
	if err != nil || !ok {
		return nil, errResponseInvalid
	}
	return response, nil
}

func (c *collector) decode(data []byte, final bool) error {
	data = append(c.partial, data...)
	complete := len(data)
	for back := 1; back <= min(utf8.UTFMax-1, len(data)) && !final; back++ {
		if tail := data[len(data)-back:]; utf8.RuneStart(tail[0]) {
			if !utf8.FullRune(tail) {
				complete -= back
			}
			break
		}
	}
	if !utf8.Valid(data[:complete]) {
		return fault.Wrap(fault.UnicodeDecodeError, nil, "The response is not UTF-8")
	}
	c.pending += string(data[:complete])
	c.partial = append([]byte(nil), data[complete:]...)
	return nil
}

func terminal(frame string) (record.Object, error) {
	var lines []string
	for _, line := range strings.FieldsFunc(frame, func(r rune) bool { return r == '\n' || r == '\r' }) {
		if data, ok := strings.CutPrefix(line, "data:"); ok {
			lines = append(lines, strings.TrimLeft(data, " "))
		}
	}
	data := strings.Join(lines, "\n")
	if data == "" || data == "[DONE]" {
		return nil, nil
	}
	value, err := decodeText([]byte(data))
	if err != nil {
		if fault.IsRefusal(err) {
			return nil, errStreamInvalid
		}
		return nil, err
	}
	event, ok := value.(record.Object)
	if !ok {
		return nil, fault.Wrap("AttributeError", nil, "The event is not an object")
	}
	switch kind, _ := event.Get("type"); kind {
	case "response.completed", "response.incomplete", "response.failed":
		given, _ := event.Get("response")
		response, ok := given.(record.Object)
		if !ok {
			return nil, errStreamInvalid
		}
		return response, nil
	case "error":
		if slices.Contains(busy, codeOf(event)) {
			return nil, errUnavailable
		}
		return nil, errStreamFailed
	}
	return nil, nil
}

func codeOf(event record.Object) string {
	if nested, _ := event.Get("error"); nested != nil {
		if inner, ok := nested.(record.Object); ok {
			event = inner
		}
	}
	value, _ := event.Get("code")
	text, _ := value.(string)
	return text
}
