package httpx

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/url"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/net/http/httpproxy"

	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const (
	keepAliveExpiry      = 5 * time.Second
	keepAliveConnections = 20
)

type Options struct {
	Connect        time.Duration
	ResponseHeader time.Duration
	Read           time.Duration
	MaxRedirects   int
	Jar            http.CookieJar
	HTTP1Only      bool
	UseProxyEnv    bool
	UserAgent      string
	Transport      http.RoundTripper
}

type Doer interface {
	Do(req *http.Request) (*http.Response, error)
}

func NewClient(o Options) *http.Client {
	header := o.ResponseHeader
	if header == 0 {
		header = o.Read
	}
	base, dials := o.Transport, false
	if base == nil {
		base, dials = newTransport(o, header), true
	}
	return &http.Client{
		Transport:     &roundTripper{base: base, dials: dials, read: o.Read, userAgent: o.UserAgent},
		CheckRedirect: redirectPolicy(o.MaxRedirects),
		Jar:           o.Jar,
	}
}

func newTransport(o Options, header time.Duration) *http.Transport {
	t := &http.Transport{
		DialContext:           dialer(o.Connect),
		TLSHandshakeTimeout:   o.Connect,
		ResponseHeaderTimeout: header,
		IdleConnTimeout:       keepAliveExpiry,
		MaxIdleConns:          keepAliveConnections,
		MaxIdleConnsPerHost:   keepAliveConnections,
		DisableCompression:    true,
		ForceAttemptHTTP2:     !o.HTTP1Only,
	}
	if o.HTTP1Only {
		t.TLSClientConfig = &tls.Config{NextProtos: []string{"http/1.1"}}
		t.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
	}
	if o.UseProxyEnv {
		proxy := httpproxy.FromEnvironment().ProxyFunc()
		t.Proxy = func(req *http.Request) (*url.URL, error) { return proxy(req.URL) }
	}
	return t
}

type dialCheck func(network, address string) error

var guard atomic.Pointer[dialCheck]

func GuardDial(allow func(network, address string) error) {
	if allow == nil {
		guard.Store(nil)
		return
	}
	check := dialCheck(allow)
	guard.Store(&check)
}

func allowed(network, address string) error {
	if check := guard.Load(); check != nil {
		return (*check)(network, address)
	}
	return nil
}

func dialer(connect time.Duration) func(ctx context.Context, network, address string) (net.Conn, error) {
	d := net.Dialer{Timeout: connect, Control: func(network, address string, _ syscall.RawConn) error {
		return allowed(network, address)
	}}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		if err := allowed(network, address); err != nil {
			return nil, &net.OpError{Op: "dial", Net: network, Err: err}
		}
		return d.DialContext(ctx, network, address)
	}
}

func redirectPolicy(limit int) func(req *http.Request, via []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if limit <= 0 {
			return http.ErrUseLastResponse
		}
		if len(via) > limit {
			return fault.Wrap(fault.TooManyRedirects, nil, "Exceeded maximum allowed redirects.")
		}
		if via[0].Header.Get("Referer") == "" {
			req.Header.Del("Referer")
		}
		hops := append(append([]*http.Request{}, via...), req)
		for i := 1; i < len(hops); i++ {
			if !keepsAuthorization(hops[i-1].URL, hops[i].URL) {
				req.Header.Del("Authorization")
			}
		}
		return nil
	}
}

func keepsAuthorization(from, to *url.URL) bool {
	if from.Hostname() != to.Hostname() {
		return false
	}
	if from.Scheme == to.Scheme && port(from) == port(to) {
		return true
	}
	return from.Scheme == "http" && port(from) == "80" && to.Scheme == "https" && port(to) == "443"
}

func port(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}
