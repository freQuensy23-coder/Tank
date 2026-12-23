package clickhouse

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"iter"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	marketDatabase = "mkt"
	connectTimeout = 10 * time.Second
	headerTimeout  = 120 * time.Second
	errorTextLimit = 500
	exceptionLine  = `{"exception": `
)

type Client struct {
	base     string
	user     string
	password string
	database string
	http     *http.Client
	version  *atomic.Uint64
}

func New(rawURL string, user, password *string, database string) (*Client, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return nil, fault.Value("Invalid ClickHouse URL")
	}
	c := &Client{user: "default", database: database, version: &atomic.Uint64{}}
	if u.User != nil {
		if name := u.User.Username(); name != "" {
			c.user = name
		}
		c.password, _ = u.User.Password()
	}
	if user != nil {
		c.user = *user
	}
	if password != nil {
		c.password = *password
	}
	if c.database == "" {
		c.database = marketDatabase
	}
	scheme := u.Scheme
	if scheme == "" {
		scheme = "http"
	}
	c.base = scheme + "://" + u.Host + "/"
	c.http = &http.Client{
		Transport: &http.Transport{
			DialContext:           (&net.Dialer{Timeout: connectTimeout}).DialContext,
			TLSHandshakeTimeout:   connectTimeout,
			ResponseHeaderTimeout: headerTimeout,
			MaxIdleConnsPerHost:   20,
			IdleConnTimeout:       5 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return c, nil
}

func (c *Client) Database() string { return c.database }

func (c *Client) WithDatabase(name string) *Client {
	other := *c
	other.database = name
	return &other
}

func (c *Client) Close() { c.http.CloseIdleConnections() }

func (c *Client) NextVersion() uint64 {
	for {
		last := c.version.Load()
		next := max(uint64(clock.System{}.Now().UnixNano()), last+1)
		if c.version.CompareAndSwap(last, next) {
			return next
		}
	}
}

func (c *Client) Rows(ctx context.Context, query string, params Params) ([]record.Record, error) {
	rows := []record.Record{}
	for line, err := range c.Stream(ctx, query, params) {
		if err != nil {
			return nil, err
		}
		row, err := record.DecodeRecord(line)
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func (c *Client) Stream(ctx context.Context, query string, params Params) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) {
		body, err := c.post(ctx, strings.NewReader(rewrite(query, c.database)+" FORMAT JSONEachRow"), params)
		if err != nil {
			yield(nil, err)
			return
		}
		defer func() { _ = body.Close() }()
		reader := bufio.NewReaderSize(body, 64<<10)
		for {
			line, err := reader.ReadBytes('\n')
			if err != nil && !errors.Is(err, io.EOF) {
				yield(nil, transportError(err))
				return
			}
			line = bytes.TrimRight(line, "\r\n")
			if len(line) > 0 {
				if line[0] != '{' || bytes.HasPrefix(line, []byte(exceptionLine)) {
					rest, _ := io.ReadAll(reader)
					yield(nil, &StatusError{Status: http.StatusOK, Body: string(line) + "\n" + string(rest)})
					return
				}
				if !yield(line, nil) {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}
}

func (c *Client) Exec(ctx context.Context, query string, params Params) error {
	return c.discard(c.post(ctx, strings.NewReader(rewrite(query, c.database)), params))
}

func (c *Client) Insert(ctx context.Context, table string, lines [][]byte) error {
	if len(lines) == 0 {
		return nil
	}
	var body bytes.Buffer
	body.WriteString(rewrite("INSERT INTO "+table+" FORMAT JSONEachRow", c.database))
	for _, line := range lines {
		body.WriteByte('\n')
		body.Write(line)
	}
	return c.discard(c.post(ctx, &body, nil))
}

func (c *Client) discard(body io.ReadCloser, err error) error {
	if err != nil {
		return err
	}
	_, err = io.Copy(io.Discard, body)
	if closeErr := body.Close(); err == nil {
		err = closeErr
	}
	return transportError(err)
}

func (c *Client) post(ctx context.Context, body io.Reader, params Params) (io.ReadCloser, error) {
	settings := url.Values{
		"date_time_output_format":                     {"iso"},
		"output_format_json_quote_64bit_integers":     {"0"},
		"output_format_json_quote_decimals":           {"0"},
		"do_not_merge_across_partitions_select_final": {"1"},
		"use_skip_indexes_if_final":                   {"0"},
		"max_query_size":                              {strconv.Itoa(256 << 20)},
		"max_partitions_per_insert_block":             {"1000"},
	}
	for name, value := range params {
		settings.Set("param_"+name, value)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"?"+settings.Encode(), body)
	if err != nil {
		return nil, transportError(err)
	}
	req.Header.Set("X-ClickHouse-User", c.user)
	req.Header.Set("X-ClickHouse-Key", c.password)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, transportError(err)
	}
	if resp.StatusCode == http.StatusOK {
		return resp.Body, nil
	}
	defer func() { _ = resp.Body.Close() }()
	text, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, transportError(err)
	}
	return nil, &StatusError{Status: resp.StatusCode, Body: string(text)}
}

func transportError(err error) error {
	var wrapped *url.Error
	if errors.As(err, &wrapped) {
		err = wrapped.Err
	}
	if err == nil || errors.Is(err, context.Canceled) {
		return err
	}
	for cause := err; cause != nil; cause = errors.Unwrap(cause) {
		if cause == context.DeadlineExceeded {
			return err
		}
	}
	kind := fault.TransportError
	var timeout interface{ Timeout() bool }
	timedOut := errors.As(err, &timeout) && timeout.Timeout()
	var op *net.OpError
	dialing := errors.As(err, &op) && op.Op == "dial"
	switch {
	case dialing && timedOut:
		kind = fault.ConnectTimeout
	case dialing:
		kind = fault.ConnectError
	case timedOut:
		kind = fault.ReadTimeout
	}
	return fault.Wrap(kind, err, "%s", err.Error())
}

type StatusError struct {
	Status int
	Body   string
}

func (e *StatusError) Error() string {
	text := []rune(strings.ToValidUTF8(e.Body, "\uFFFD"))
	return "ClickHouse " + strconv.Itoa(e.Status) + ": " + string(text[:min(len(text), errorTextLimit)])
}

func (e *StatusError) ErrorKind() string { return string(fault.RuntimeError) }
