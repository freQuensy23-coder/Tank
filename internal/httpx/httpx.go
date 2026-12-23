package httpx

import (
	"context"
	"net/http"
	"net/url"
	"time"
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

func NewClient(o Options) *http.Client
func GuardDial(allow func(network, address string) error)
func ReadLimited(resp *http.Response, limit int64) ([]byte, error)
func Classify(err error) error
func NotSent(err error) bool
func RetryAfter(h http.Header, now time.Time) (d time.Duration, ok bool)
func IsExchangeHost(host string) bool
func ValidatePublicURL(raw string) (*url.URL, error)
func StripURL(err error) error

type StatusError struct {
	Status int
	Header http.Header
	Body   []byte
	URL    string
	Text   string
}

func NewStatusError(resp *http.Response, body []byte) *StatusError
func (e *StatusError) Error() string
func (e *StatusError) ErrorKind() string

type Doer interface {
	Do(req *http.Request) (*http.Response, error)
}

func WithRequestTrace(ctx context.Context) (context.Context, func() (wrote bool))
