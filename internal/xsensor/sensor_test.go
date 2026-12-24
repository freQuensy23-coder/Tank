package xsensor_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/xsensor"
)

const (
	address = "https://api.apify.com/v2/actors/actor/run-sync?build=direct&memory=256&timeout=110"
	token   = "FAKE-token"
)

type answer struct {
	status int
	body   string
	header map[string]string
}

type actor struct {
	t       *testing.T
	answers []answer
	bodies  []string
	headers []http.Header
	targets []string
}

func (a *actor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		a.t.Error(err)
	}
	a.bodies = append(a.bodies, string(body))
	a.headers = append(a.headers, r.Header)
	a.targets = append(a.targets, r.Method+" "+r.Host+r.URL.RequestURI())
	next := a.answers[0]
	a.answers = a.answers[1:]
	w.Header()["Date"] = nil
	for name, value := range next.header {
		w.Header().Set(name, value)
	}
	w.WriteHeader(next.status)
	if _, err := io.WriteString(w, next.body); err != nil {
		a.t.Error(err)
	}
}

func sensor(t *testing.T, d xsensor.Deps, answers ...answer) (*xsensor.Sensor, *actor) {
	t.Helper()
	a := &actor{t: t, answers: answers}
	d.Transport = testkit.Transport(t, a)
	s, err := xsensor.New(d)
	if err != nil {
		t.Fatal(err)
	}
	return s, a
}

func post(id, author, text string) string {
	return `{"id":"` + id + `","author":"` + author + `","text":"` + text + `","publishedTs":1792598834.0,` +
		`"publishedAt":"2026-10-21T16:07:14+00:00","url":"https://x.com/` + author + `/status/` + id + `"}`
}

func account(handle string, gap bool) string {
	return `{"handle":"` + handle + `","status":"ok","scanTs":1.0,"posts":5,"historyGap":` + strconv.FormatBool(gap) + `}`
}

func failed(handle string) string {
	return `{"handle":"` + handle + `","status":"failed","scanTs":1.0,"error":"PUBLIC_PROFILE_HTTP_404"}`
}

func run(health, cause string, posts, accounts []string, cursors string) answer {
	return answer{status: http.StatusCreated, body: `{"schemaVersion":1,"health":"` + health + `","posts":[` +
		strings.Join(posts, ",") + `],"accounts":[` + strings.Join(accounts, ",") + `],"nextCursors":` + cursors +
		`,"error":` + cause + `}`}
}

func same(t *testing.T, name string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %#v, want %#v", name, got, want)
	}
}

func TestPort_first_run_is_a_baseline_then_only_posts_above_the_cursor_are_new(t *testing.T) {
	s, a := sensor(t, xsensor.Deps{Token: token, UserAgent: "Tank test"},
		run("healthy", "null", []string{post("100", "ethereum", "Text"), post("90", "AyaMiyagotchi", "Text")},
			[]string{account("ethereum", false), account("AyaMiyagotchi", false)},
			`{"ethereum":"100","ayamiyagotchi":"90"}`),
		run("degraded", "null",
			[]string{post("105", "ethereum", "New"), post("100", "ethereum", "Text"), post("90", "AyaMiyagotchi", "Text")},
			[]string{account("ethereum", false), account("AyaMiyagotchi", true), failed("gone")},
			`{"ethereum":"105","ayamiyagotchi":"90"}`))
	raw := a.answers[1].body
	ctx := testkit.Context(t)

	first, err := s.Posts(ctx, address, []string{"ethereum", "AyaMiyagotchi"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	same(t, "rows", len(first.Rows), 0)
	same(t, "cursors", first.Cursors, map[string]string{"ethereum": "100", "ayamiyagotchi": "90"})
	same(t, "request", a.bodies[0], `{"handles":["ethereum","AyaMiyagotchi"]}`)
	same(t, "authorization", a.headers[0].Get("Authorization"), "Bearer "+token)
	same(t, "content type", a.headers[0].Get("Content-Type"), "application/json")
	same(t, "user agent", a.headers[0].Get("User-Agent"), "Tank test")
	same(t, "target", a.targets[0], "POST "+strings.TrimPrefix(address, "https://"))

	cursors := first.Cursors
	cursors["removed"] = "1"
	second, err := s.Posts(ctx, address, []string{"ethereum", "AyaMiyagotchi", "gone"}, cursors)
	if err != nil {
		t.Fatal(err)
	}
	sent, err := record.DecodeRecord([]byte(a.bodies[1]))
	if err != nil {
		t.Fatal(err)
	}
	same(t, "sent cursors", sent["cursors"], any(record.Record{"ethereum": "100", "ayamiyagotchi": "90"}))
	if len(second.Rows) != 1 {
		t.Fatalf("rows = %v", second.Rows)
	}
	row := second.Rows[0]
	same(t, "external_id", row["external_id"], any("105"))
	same(t, "text", row["text"], any("New"))
	same(t, "published_at", row["published_at"], any("2026-10-21T16:07:14Z"))
	same(t, "payload", row[xsensor.PayloadKey], any([]byte(raw)))
	same(t, "cursors", second.Cursors,
		map[string]string{"ethereum": "105", "ayamiyagotchi": "90", "removed": "1"})
	same(t, "failures", second.Failures, []record.Record{{"account": "gone", "reason": "PUBLIC_PROFILE_HTTP_404"}})
	same(t, "gaps", second.Gaps, []string{"AyaMiyagotchi"})
}

func TestPort_a_failed_or_unreadable_run_raises(t *testing.T) {
	cases := []struct {
		name string
		answer
		kind, text string
	}{
		{
			"failed", run("failed", `"PUBLIC_SOURCE_UNAVAILABLE"`, nil, []string{failed("ethereum")}, `{}`),
			"RuntimeError", "Apify X run failed: PUBLIC_SOURCE_UNAVAILABLE",
		},
		{
			"refused", answer{status: 400, body: `{"error":{"type":"run-failed"}}`},
			"ApifyRunFailed", "Apify X run request failed: Client error '400 Bad Request' for url '" + address +
				"'\nFor more information check: https://developer.mozilla.org/en-US/docs/Web/HTTP/Status/400",
		},
		{
			"incomplete", answer{status: 201, body: `{"health":"healthy","posts":[],"accounts":[]}`},
			"ValidationError", "1 validation error for ApifyRun\nnextCursors\n  Field required [type=missing]",
		},
		{
			"not JSON", answer{status: 200, body: `<html>`},
			"ValidationError", "1 validation error for ApifyRun\n  Invalid JSON: " +
				"Expecting value: line 1 column 1 (char 0) [type=json_invalid]",
		},
		{
			"not followed", answer{status: 304},
			"ApifyRunFailed", "Apify X run request failed: Redirect response '304 Not Modified' for url '" + address +
				"'\nFor more information check: https://developer.mozilla.org/en-US/docs/Web/HTTP/Status/304",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, a := sensor(t, xsensor.Deps{Token: token}, c.answer)
			_, err := s.Posts(testkit.Context(t), address, []string{"ethereum"}, map[string]string{"ethereum": "1"})
			if err == nil {
				t.Fatal("no error")
			}
			same(t, "kind", fault.KindOf(err), c.kind)
			same(t, "text", err.Error(), c.text)
			same(t, "requests", len(a.bodies), 1)
		})
	}
}

func TestPort_a_missing_token_is_named(t *testing.T) {
	s, a := sensor(t, xsensor.Deps{})
	_, err := s.Posts(testkit.Context(t), address, []string{"ethereum"}, nil)
	if fault.KindOf(err) != "ValueError" || err.Error() != "APIFY_API_TOKEN is not set" {
		t.Fatalf("error = %v", err)
	}
	same(t, "requests", len(a.bodies), 0)
}

func TestPort_an_illegal_token_is_not_shown(t *testing.T) {
	secret := "FAKE secret\n"
	for _, transport := range []http.RoundTripper{
		nil,
		testkit.RoundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New(`Illegal header value b'Bearer FAKE secret\n'`)
		}),
	} {
		s, err := xsensor.New(xsensor.Deps{Token: secret, Transport: transport})
		if err != nil {
			t.Fatal(err)
		}
		_, err = s.Posts(testkit.Context(t), "https://127.0.0.1:1/run", []string{"a"}, nil)
		if fault.KindOf(err) != "RuntimeError" {
			t.Fatalf("error = %v", err)
		}
		if text := err.Error(); strings.Contains(text, "FAKE") || strings.Contains(text, "secret") ||
			!strings.HasPrefix(text, "Apify X run request failed: ") {
			t.Errorf("text = %q", text)
		}
		for cause := errors.Unwrap(err); cause != nil; cause = errors.Unwrap(cause) {
			t.Errorf("the cause %q stays reachable", cause)
		}
	}
}

func TestPort_run_sync_http_error_keeps_status_every_header_and_the_whole_redacted_body(t *testing.T) {
	small := `{"error":{"type":"run-timeout","message":"Actor run timed out; token=` + token + `"}}`
	large := "Bearer " + token + " " + strings.Repeat("x", 30000) + " END"
	headers := map[string]string{"Content-Type": "application/json", "Set-Cookie": "session=s", "X-Auth": token}
	for _, c := range []struct{ sent, shown string }{
		{small, `{"error":{"type":"run-timeout","message":"Actor run timed out; token=[REDACTED]"}}`},
		{large, "Bearer [REDACTED] " + strings.Repeat("x", 30000) + " END"},
		{"\xff" + token, "\ufffd[REDACTED]"},
	} {
		headers["Content-Length"] = strconv.Itoa(len(c.sent))
		s, _ := sensor(t, xsensor.Deps{Token: token}, answer{status: 400, body: c.sent, header: headers})
		_, err := s.Posts(testkit.Context(t), address, []string{"ethereum"}, map[string]string{"ethereum": "1"})
		var refused *xsensor.RunFailedError
		if !errors.As(err, &refused) {
			t.Fatalf("error = %v", err)
		}
		same(t, "failure", refused.Failure, record.Record{
			"account": nil,
			"reason":  "APIFY_RUN_HTTP_ERROR",
			"error":   "Client error '400 Bad Request' for url '" + address + "'",
			"response": record.Record{
				"status":        400,
				"reason_phrase": "Bad Request",
				"headers": record.Object{
					{Key: "content-length", Value: strconv.Itoa(len(c.sent))},
					{Key: "content-type", Value: "application/json"},
					{Key: "set-cookie", Value: "session=s"},
					{Key: "x-auth", Value: "[REDACTED]"},
				},
				"body":       c.shown,
				"body_bytes": len(c.sent),
			},
		})
	}
}

func TestACancelledRunKeepsItsName(t *testing.T) {
	s, _ := sensor(t, xsensor.Deps{Token: token})
	ctx, cancel := context.WithCancel(testkit.Context(t))
	cancel()
	_, err := s.Posts(ctx, address, []string{"a"}, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v", err)
	}
}

func TestCheckAsksForEveryRegisteredAccount(t *testing.T) {
	accounts := []record.Record{
		{"handle": "@Uniswap", "role": "ORGANIZATION"},
		{"handle": "gone", "role": "OTHER"},
		{"handle": "uniswap", "role": "FOUNDER"},
	}
	s, a := sensor(t, xsensor.Deps{Accounts: accounts}, answer{status: 200}, answer{status: 404})
	found, err := s.Check(testkit.Context(t), true)
	if err != nil {
		t.Fatal(err)
	}
	same(t, "results", found, []record.Record{
		{"handle": "uniswap", "exists": true, "identity_status": "REQUIRES_OWNER_EVIDENCE", "role": "FOUNDER"},
		{"handle": "gone", "exists": false, "identity_status": "REQUIRES_OWNER_EVIDENCE", "role": "OTHER"},
	})
	same(t, "targets", a.targets, []string{
		"GET publish.twitter.com/oembed?url=https%3A%2F%2Fx.com%2Funiswap",
		"GET publish.twitter.com/oembed?url=https%3A%2F%2Fx.com%2Fgone",
	})
}

func TestCheckRecordsARequestThatFailed(t *testing.T) {
	refuse := testkit.RoundTripFunc(func(*http.Request) (*http.Response, error) { return nil, io.ErrUnexpectedEOF })
	s, err := xsensor.New(xsensor.Deps{Accounts: []record.Record{{"handle": "a"}}, Transport: refuse})
	if err != nil {
		t.Fatal(err)
	}
	found, err := s.Check(testkit.Context(t), true)
	if err != nil {
		t.Fatal(err)
	}
	same(t, "results", found, []record.Record{{"handle": "a", "exists": nil, "error": "unexpected EOF"}})
	if found, err = s.Check(testkit.Context(t), false); found != nil || err != nil {
		t.Errorf("without accounts = %v, %v", found, err)
	}
	ctx, cancel := context.WithCancel(testkit.Context(t))
	cancel()
	if _, err = s.Check(ctx, true); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled = %v", err)
	}
}

func TestProblemsOfAnAnswerAreNamedInOneOrder(t *testing.T) {
	want := "3 validation errors for ApifyRun\n" +
		"nextCursors.a\n  Input should be a valid string [type=string_type]\n" +
		"nextCursors.b\n  Input should be a valid string [type=string_type]\n" +
		"nextCursors.c\n  Input should be a valid string [type=string_type]"
	for range 20 {
		s, _ := sensor(t, xsensor.Deps{Token: token}, run("healthy", "null", nil, nil, `{"c":1,"a":2,"b":3}`))
		_, err := s.Posts(testkit.Context(t), address, nil, nil)
		if err == nil || err.Error() != want {
			t.Fatalf("error = %v", err)
		}
	}
}

func TestAFailedFirstRunHasCursors(t *testing.T) {
	broken := `{"handle":"a","status":"failed","posts":0,"diagnostics":{"attempts":[]}}`
	s, _ := sensor(t, xsensor.Deps{Token: token}, run("failed", `"DOWN"`, nil, []string{broken}, `{}`))
	found, err := s.Posts(testkit.Context(t), address, []string{"a"}, nil)
	if err != nil || !found.Failed || found.Cursors == nil {
		t.Errorf("scan = %+v, %v", found, err)
	}
}
