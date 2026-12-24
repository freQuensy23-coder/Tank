package httpx

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const captureRateLimited fault.Kind = "CaptureRateLimited"

var ErrTooLarge = errors.New("response is larger than the limit")

type phaseError struct {
	cause      error
	connecting bool
	notSent    bool
}

func (e *phaseError) Error() string { return e.cause.Error() }
func (e *phaseError) Unwrap() error { return e.cause }

func (e *phaseError) Timeout() bool { return timedOut(e.cause) }

func ReadLimited(resp *http.Response, limit int64) ([]byte, error) {
	var body io.Reader = resp.Body
	if limit < math.MaxInt64 {
		body = io.LimitReader(body, limit+1)
	}
	data, err := io.ReadAll(body)
	if closeErr := resp.Body.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, ErrTooLarge
	}
	return data, nil
}

func Classify(err error) error {
	if err == nil {
		return nil
	}
	var kinded fault.Kinded
	if errors.As(err, &kinded) {
		return StripURL(err)
	}
	return fault.Wrap(kindOf(err), StripURL(err), "%s", withoutURL(err))
}

func kindOf(err error) fault.Kind {
	if errors.Is(err, context.Canceled) {
		return fault.CancelledError
	}
	if connecting(err) {
		if timedOut(err) {
			return fault.ConnectTimeout
		}
		return fault.ConnectError
	}
	if callerDeadline(err) {
		return fault.TimeoutError
	}
	if timedOut(err) {
		return fault.ReadTimeout
	}
	return brokenPhase(err)
}

func brokenPhase(err error) fault.Kind {
	var op *net.OpError
	switch {
	case errors.As(err, &op) && op.Op == "read":
		return fault.ReadError
	case errors.As(err, &op) && op.Op == "write":
		return fault.WriteError
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF),
		strings.Contains(err.Error(), "malformed "), strings.Contains(err.Error(), "server closed idle connection"):
		return fault.RemoteProtocolError
	case strings.Contains(err.Error(), "unsupported protocol scheme"):
		return fault.UnsupportedProtocol
	}
	return fault.TransportError
}

func IsTimeout(err error) bool {
	switch fault.Kind(fault.KindOf(Classify(err))) {
	case fault.ConnectTimeout, fault.ReadTimeout, fault.WriteTimeout:
		return true
	}
	return false
}

func IsTransport(err error) bool {
	switch fault.Kind(fault.KindOf(Classify(err))) {
	case fault.TransportError, fault.ConnectError, fault.ReadError, fault.WriteError, fault.RemoteProtocolError,
		fault.UnsupportedProtocol, captureRateLimited:
		return true
	}
	return IsTimeout(err)
}

func IsRequestError(err error) bool {
	switch fault.Kind(fault.KindOf(Classify(err))) {
	case fault.TooManyRedirects, fault.DecodingError:
		return true
	}
	return IsTransport(err)
}

func IsHTTPError(err error) bool {
	return fault.KindOf(Classify(err)) == string(fault.HTTPStatusError) || IsRequestError(err)
}

func connecting(err error) bool {
	var phase *phaseError
	if errors.As(err, &phase) {
		return phase.connecting && !callerDeadline(phase.cause)
	}
	var (
		op          *net.OpError
		dns         *net.DNSError
		certificate *tls.CertificateVerificationError
		authority   x509.UnknownAuthorityError
		hostname    x509.HostnameError
		invalid     x509.CertificateInvalidError
		record      tls.RecordHeaderError
	)
	return errors.As(err, &op) && op.Op == "dial" || errors.As(err, &dns) || errors.As(err, &certificate) ||
		errors.As(err, &authority) || errors.As(err, &hostname) || errors.As(err, &invalid) || errors.As(err, &record)
}

func callerDeadline(err error) bool {
	for ; err != nil; err = errors.Unwrap(err) {
		if err == context.DeadlineExceeded {
			return true
		}
	}
	return false
}

func timedOut(err error) bool {
	var timeout interface{ Timeout() bool }
	return errors.As(err, &timeout) && timeout.Timeout()
}

func NotSent(err error) bool {
	var phase *phaseError
	if errors.As(err, &phase) {
		return phase.notSent
	}
	return err != nil && connecting(err)
}

func WithRequestTrace(ctx context.Context) (context.Context, func() (wrote bool)) {
	var connected atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { connected.Store(true) },
	})
	return ctx, connected.Load
}

var urlText = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s"'<>]+`)

func withoutURL(err error) string {
	text := err.Error()
	var wrapped *url.Error
	if errors.As(err, &wrapped) {
		text = strings.ReplaceAll(text, wrapped.Error(), wrapped.Err.Error())
	}
	return urlText.ReplaceAllString(text, "[url]")
}

type strippedError struct {
	text  string
	cause error
}

func (e *strippedError) Error() string { return e.text }
func (e *strippedError) Unwrap() error { return e.cause }

func StripURL(err error) error {
	if err == nil {
		return nil
	}
	var status *StatusError
	if errors.As(err, &status) {
		clean := *status
		clean.Text = urlText.ReplaceAllString(status.Text, "[url]")
		clean.URL = ""
		clean.Header = status.Header.Clone()
		clean.Header.Del("Location")
		return &clean
	}
	text := withoutURL(err)
	var wrapped *url.Error
	if errors.As(err, &wrapped) {
		return &strippedError{text: text, cause: wrapped.Err}
	}
	if text == err.Error() {
		return err
	}
	return &strippedError{text: text, cause: err}
}

type StatusError struct {
	Status int
	Header http.Header
	Body   []byte
	URL    string
	Text   string
}

func NewStatusError(resp *http.Response, body []byte) *StatusError {
	e := &StatusError{Status: resp.StatusCode, Header: resp.Header.Clone(), Body: body}
	if resp.Request != nil && resp.Request.URL != nil {
		e.URL = resp.Request.URL.String()
	}
	code := strconv.Itoa(resp.StatusCode)
	reason := strings.TrimPrefix(strings.TrimPrefix(resp.Status, code), " ")
	if resp.Status == "" {
		reason = http.StatusText(resp.StatusCode)
	}
	e.Text = statusClass(resp.StatusCode) + " '" + code + " " + reason + "' for url '" + e.URL + "'\n"
	if location, ok := redirectLocation(resp); ok {
		e.Text += "Redirect location: '" + location + "'\n"
	}
	e.Text += "For more information check: https://developer.mozilla.org/en-US/docs/Web/HTTP/Status/" + code
	return e
}

func (e *StatusError) Error() string     { return e.Text }
func (e *StatusError) ErrorKind() string { return string(fault.HTTPStatusError) }

func statusClass(status int) string {
	switch status / 100 {
	case 1:
		return "Informational response"
	case 3:
		return "Redirect response"
	case 4:
		return "Client error"
	case 5:
		return "Server error"
	}
	return "Invalid status code"
}

func redirectLocation(resp *http.Response) (string, bool) {
	switch resp.StatusCode {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		values := resp.Header.Values("Location")
		return strings.Join(values, ", "), len(values) > 0
	}
	return "", false
}
