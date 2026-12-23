package testkit

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

type RoundTripFunc func(req *http.Request) (*http.Response, error)

func (f RoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func Server(t testing.TB, handler http.Handler) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server
}

func Transport(t testing.TB, handler http.Handler) http.RoundTripper {
	t.Helper()
	server := Server(t, handler)
	target, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse the address of the loopback server: %v", err)
	}
	direct := &http.Transport{}
	t.Cleanup(direct.CloseIdleConnections)
	return RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		routed := req.Clone(req.Context())
		if routed.Host == "" {
			routed.Host = req.URL.Host
		}
		routed.URL.Scheme = target.Scheme
		routed.URL.Host = target.Host
		resp, err := direct.RoundTrip(routed)
		if err != nil {
			return nil, err
		}
		resp.Request = req
		return resp, nil
	})
}
