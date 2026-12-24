package clickhouse

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
)

type request struct {
	query  url.Values
	header http.Header
	body   string
}

func fake(t *testing.T, status int, answer string) (*Client, *[]request) {
	t.Helper()
	seen := &[]request{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		*seen = append(*seen, request{r.URL.Query(), r.Header, string(body)})
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(server.Close)
	client, err := New(strings.Replace(server.URL, "http://", "http://reader:from-url@", 1), nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return client, seen
}

func TestRowsSendTheSettingsAndDecodeIntegersExactly(t *testing.T) {
	client, seen := fake(t, 200, "{\"n\":9007199254740993,\"x\":1.5}\n\n{\"n\":1}\n")
	rows, err := client.Rows(context.Background(), "SELECT * FROM mkt.trades WHERE a = {p0:String}", Params{"p0": "v&1"})
	if err != nil || len(rows) != 2 {
		t.Fatalf("%v %v", rows, err)
	}
	if n, ok := rows[0]["n"].(interface{ String() string }); !ok || n.String() != "9007199254740993" {
		t.Fatalf("%#v", rows[0]["n"])
	}
	got := (*seen)[0]
	if got.body != "SELECT * FROM mkt.trades WHERE a = {p0:String} FORMAT JSONEachRow" {
		t.Fatal(got.body)
	}
	for name, want := range map[string]string{
		"date_time_output_format": "iso", "output_format_json_quote_64bit_integers": "0",
		"output_format_json_quote_decimals": "0", "do_not_merge_across_partitions_select_final": "1",
		"use_skip_indexes_if_final": "0", "max_query_size": "268435456",
		"max_partitions_per_insert_block": "1000", "param_p0": "v&1",
	} {
		if got.query.Get(name) != want {
			t.Errorf("%s = %q, want %q", name, got.query.Get(name), want)
		}
	}
	if len(got.query) != 8 {
		t.Errorf("unexpected settings: %v", got.query)
	}
	if got.header.Get("X-ClickHouse-User") != "reader" || got.header.Get("X-ClickHouse-Key") != "from-url" {
		t.Errorf("credentials were not taken from the URL")
	}
}

func TestExplicitCredentialsReplaceThoseOfTheURL(t *testing.T) {
	user, password := "core", ""
	client, err := New("http://reader:from-url@127.0.0.1:8123/", &user, &password, "")
	if err != nil {
		t.Fatal(err)
	}
	if client.user != "core" || client.password != "" || client.base != "http://127.0.0.1:8123/" || client.Database() != "mkt" {
		t.Fatalf("%q %q %q", client.user, client.base, client.Database())
	}
	if _, err := New("not a url", nil, nil, ""); fault.KindOf(err) != "ValueError" {
		t.Fatal(err)
	}
}

func TestInsertRewritesTheTableButNotTheData(t *testing.T) {
	client, seen := fake(t, 200, "")
	replay := client.WithDatabase("replay_1")
	if err := replay.Insert(context.Background(), "mkt.trades", nil); err != nil || len(*seen) != 0 {
		t.Fatalf("an empty insert sent %d requests: %v", len(*seen), err)
	}
	if err := replay.Insert(context.Background(), "mkt.trades", [][]byte{[]byte(`{"a":"mkt"}`), []byte(`{"a":2}`)}); err != nil {
		t.Fatal(err)
	}
	if want := "INSERT INTO replay_1.trades FORMAT JSONEachRow\n{\"a\":\"mkt\"}\n{\"a\":2}"; (*seen)[0].body != want {
		t.Fatalf("%q", (*seen)[0].body)
	}
	if (*seen)[0].query.Get("input_format_null_as_default") != "0" {
		t.Fatal("ClickHouse would store a null as 0")
	}
	if client.Database() != "mkt" || replay.Database() != "replay_1" {
		t.Fatal("WithDatabase changed the original client")
	}
}

func TestStatusErrorCutsTheAnswerAtFiveHundredCharacters(t *testing.T) {
	client, _ := fake(t, 404, strings.Repeat("я", 600))
	err := client.Exec(context.Background(), "SELECT 1", nil)
	if err == nil || err.Error() != "ClickHouse 404: "+strings.Repeat("я", 500) || fault.KindOf(err) != "RuntimeError" {
		t.Fatalf("%v", err)
	}
}

func TestAnExceptionInsideASuccessfulAnswerIsAnError(t *testing.T) {
	for _, exception := range []string{"Code: 241. DB::Exception: memory", `{"exception": "Code: 241. DB::Exception: memory"}`} {
		client, _ := fake(t, 200, "{\"exception\":\"a stored value\"}\n"+exception+"\n")
		lines := 0
		var last error
		for line, err := range client.Stream(context.Background(), "SELECT 1", nil) {
			if last = err; err == nil && string(line) == `{"exception":"a stored value"}` {
				lines++
			}
		}
		if lines != 1 || last == nil || last.Error() != "ClickHouse 200: "+exception+"\n" {
			t.Fatalf("%d lines, %v", lines, last)
		}
	}
}

func TestTransportErrorsHideTheRequestAddress(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	client, err := New(server.URL, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	err = client.Exec(context.Background(), "SELECT 1", Params{"p0": "private-value"})
	if fault.KindOf(err) != "ConnectError" || strings.Contains(err.Error(), "private-value") {
		t.Fatalf("%s %v", fault.KindOf(err), err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := client.Exec(cancelled, "SELECT 1", nil); fault.KindOf(err) != "CancelledError" {
		t.Fatalf("%s %v", fault.KindOf(err), err)
	}
}

func TestAnAnswerThatStopsInTheMiddleEnds(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "{\"n\":1}\n")
		w.(http.Flusher).Flush()
		<-release
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) })
	client, err := newClient(server.URL, nil, nil, "", 100*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := client.Rows(ctx, "SELECT 1", nil); fault.KindOf(err) != "ReadTimeout" {
		t.Fatalf("%s %v", fault.KindOf(err), err)
	}
}

func TestVersionsGrowAcrossDatabases(t *testing.T) {
	client, err := New("http://127.0.0.1:1", nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	replay := client.WithDatabase("replay_1")
	last := uint64(0)
	for range 1000 {
		for _, c := range []*Client{client, replay} {
			next := c.NextVersion()
			if next <= last {
				t.Fatalf("%d after %d", next, last)
			}
			last = next
		}
	}
}
