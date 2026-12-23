package httpx

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptrace"
	"sync"
	"sync/atomic"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
)

type roundTripper struct {
	base      http.RoundTripper
	dials     bool
	read      time.Duration
	userAgent string
}

func (t *roundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithCancelCause(req.Context())
	var asked, connected atomic.Bool
	upload := &stallTimer{base: context.WithoutCancel(ctx), expired: func() { cancel(errStalledWrite) }}
	if t.dials {
		upload.limit = t.read
	}
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GetConn:      func(string) { asked.Store(true) },
		GotConn:      func(httptrace.GotConnInfo) { connected.Store(true); upload.restart() },
		WroteRequest: func(httptrace.WroteRequestInfo) { upload.finish() },
	})
	resp, err := t.base.RoundTrip(t.prepare(req, ctx, upload))
	upload.finish()
	if err != nil {
		if cause := context.Cause(ctx); errors.Is(cause, errStalledWrite) {
			err = cause
		}
		cancel(nil)
		if !t.dials {
			return nil, err
		}
		return nil, &phaseError{
			cause:      err,
			connecting: asked.Load() && !connected.Load(),
			notSent:    !connected.Load() && req.Response == nil,
		}
	}
	if resp.Body == nil {
		resp.Body = http.NoBody
	}
	resp.Body = &limitedBody{
		body:  resp.Body,
		timer: &stallTimer{base: context.WithoutCancel(ctx), limit: t.read, expired: func() { cancel(errStalledRead) }},
		cause: func() error { return context.Cause(ctx) },
		done:  func() { cancel(nil) },
	}
	decode(resp, req.Method)
	return resp, nil
}

func (t *roundTripper) prepare(req *http.Request, ctx context.Context, upload *stallTimer) *http.Request {
	out := req.Clone(ctx)
	for _, header := range [][2]string{
		{"Accept", "*/*"},
		{"Accept-Encoding", "gzip, deflate, zstd"},
		{"Connection", "keep-alive"},
		{"User-Agent", t.userAgent},
	} {
		if _, set := out.Header[header[0]]; !set && header[1] != "" {
			out.Header.Set(header[0], header[1])
		}
	}
	if req.Body == nil || req.Body == http.NoBody {
		return out
	}
	out.Body = &uploadBody{ReadCloser: req.Body, timer: upload}
	if req.GetBody != nil {
		out.GetBody = func() (io.ReadCloser, error) {
			body, err := req.GetBody()
			if err != nil {
				return nil, err
			}
			return &uploadBody{ReadCloser: body, timer: upload}, nil
		}
	}
	return out
}

var (
	errStalledWrite = fault.Wrap(fault.TransportError, nil, "The write operation timed out")
	errStalledRead  = fault.Wrap(fault.ReadTimeout, nil, "The read operation timed out")
)

type stallTimer struct {
	base    context.Context
	limit   time.Duration
	expired func()

	mu       sync.Mutex
	stop     context.CancelFunc
	finished bool
}

func (s *stallTimer) restart() {
	if s.limit <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clear()
	if s.finished {
		return
	}
	ctx, stop := context.WithTimeout(s.base, s.limit)
	s.stop = stop
	context.AfterFunc(ctx, func() {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			s.expired()
		}
	})
}

func (s *stallTimer) pause() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clear()
}

func (s *stallTimer) finish() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.finished = true
	s.clear()
}

func (s *stallTimer) clear() {
	if s.stop != nil {
		s.stop()
		s.stop = nil
	}
}

type uploadBody struct {
	io.ReadCloser
	timer *stallTimer
}

func (b *uploadBody) Read(p []byte) (int, error) {
	b.timer.pause()
	defer b.timer.restart()
	return b.ReadCloser.Read(p)
}

type limitedBody struct {
	body  io.ReadCloser
	timer *stallTimer
	cause func() error
	done  func()
}

func (b *limitedBody) Read(p []byte) (int, error) {
	b.timer.restart()
	n, err := b.body.Read(p)
	b.timer.pause()
	if err != nil && !errors.Is(err, io.EOF) {
		if cause := b.cause(); errors.Is(cause, errStalledRead) {
			err = cause
		}
	}
	return n, err
}

func (b *limitedBody) Close() error {
	b.timer.finish()
	err := b.body.Close()
	b.done()
	return err
}
