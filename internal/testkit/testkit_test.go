package testkit

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/httpx"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

func TestClockStartsAtTheFixedInstantAndOnlyMovesOnRequest(t *testing.T) {
	fake := Clock()
	if got := fake.Now(); !got.Equal(Now()) || got.Format("2006-01-02T15:04:05Z07:00") != "2026-12-24T00:00:00Z" {
		t.Fatalf("start %s", got)
	}
	if err := fake.Sleep(Context(t), time.Hour); err != nil {
		t.Fatal(err)
	}
	if got := fake.Now().Sub(Now()); got != time.Hour {
		t.Fatalf("moved by %s", got)
	}
}

func TestContextEndsBeforeTheTestDeadline(t *testing.T) {
	ctx := Context(t)
	limit, limited := t.Deadline()
	deadline, ok := ctx.Deadline()
	if ok != limited {
		t.Fatalf("context deadline %v, test deadline %v", ok, limited)
	}
	if limited && deadline.After(limit) {
		t.Fatalf("context ends at %s, the test at %s", deadline, limit)
	}
	if ctx.Err() != nil {
		t.Fatal(ctx.Err())
	}
}

func TestEventually(t *testing.T) {
	calls := 0
	Eventually(t, time.Second, func() bool {
		calls++
		return calls == 3
	})
	if calls != 3 {
		t.Fatalf("%d calls", calls)
	}
	failure := observe(t, func(t testing.TB) {
		Eventually(t, 10*time.Millisecond, func() bool { return false })
	})
	if failure != "condition was not met within 10ms" {
		t.Fatalf("failure %q", failure)
	}
}

func TestLoopbackPolicy(t *testing.T) {
	for _, allowed := range [][2]string{
		{"tcp", "127.0.0.1:80"}, {"tcp", "127.8.9.1:80"}, {"tcp6", "[::1]:80"}, {"tcp", "localhost:80"},
		{"tcp", "LOCALHOST.:80"}, {"unix", "/run/service.sock"}, {"tcp", "127.0.0.1"},
	} {
		if err := checkAddress(allowed[0], allowed[1]); err != nil {
			t.Errorf("%v: %v", allowed, err)
		}
	}
	for _, refused := range [][2]string{
		{"tcp", "203.0.113.10:443"}, {"tcp", "offline-boundary.invalid:443"}, {"tcp", "10.0.0.1:5432"},
		{"tcp", "localhost.example.com:80"}, {"tcp", "0.0.0.0:80"}, {"tcp", "[fe80::1%lo]:80"}, {"udp", "203.0.113.10:53"}, {"tcp", ""},
	} {
		if err := checkAddress(refused[0], refused[1]); err == nil {
			t.Errorf("%v is allowed", refused)
		}
	}
}

func TestPort_external_connect_is_rejected_before_native_socket(t *testing.T) {
	client := httpx.NewClient(httpx.Options{Connect: 2 * time.Second})
	for _, target := range []string{"http://203.0.113.10/", "http://offline-boundary.invalid/"} {
		req, err := http.NewRequestWithContext(Context(t), http.MethodGet, target, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			t.Fatalf("%s answered", target)
		}
		if !strings.Contains(err.Error(), "test network policy blocked a connection to ") {
			t.Fatalf("%s: %v", target, err)
		}
	}
}

func TestPort_loopback_and_unix_remain_available(t *testing.T) {
	server := Server(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "loopback")
	}))
	req, err := http.NewRequestWithContext(Context(t), http.MethodGet, server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := httpx.NewClient(httpx.Options{Connect: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if body := readAll(t, resp); body != "loopback" {
		t.Fatalf("body %q", body)
	}
}

func TestTransportServesEveryHostFromTheHandler(t *testing.T) {
	client := &http.Client{Transport: Transport(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved" {
			http.Redirect(w, r, "/final?x=1", http.StatusFound)
			return
		}
		_, _ = io.WriteString(w, r.Method+" "+r.Host+" "+r.URL.RequestURI())
	}))}
	req, err := http.NewRequestWithContext(Context(t), http.MethodGet, "https://api.example.com/moved", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if body := readAll(t, resp); body != "GET api.example.com /final?x=1" {
		t.Fatalf("body %q", body)
	}
	if got := resp.Request.URL.String(); got != "https://api.example.com/final?x=1" {
		t.Fatalf("final address %s", got)
	}
}

func TestFixturesAreUnpacked(t *testing.T) {
	want := "{\"a\": 1, \"b\": 1.0}\n"
	absolute, err := filepath.Abs(filepath.Join("testdata", "sample.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"sample.json", "sample.json.gz", "sample.json.zst", absolute} {
		if got := string(Fixture(t, path)); got != want {
			t.Errorf("%s: %q", path, got)
		}
	}
	document, ok := FixtureJSON(t, "sample.json").(map[string]any)
	if !ok || document["b"] != float64(1) {
		t.Fatalf("document %v", document)
	}
	if failure := observe(t, func(t testing.TB) { Fixture(t, "absent.json") }); !strings.HasPrefix(failure, "read fixture: ") {
		t.Fatalf("failure %q", failure)
	}
}

func TestGenerationReadsTheRepositoryConfiguration(t *testing.T) {
	gen := Generation(t)
	want, err := os.ReadFile(filepath.Join(RepoRoot(t), "config", "thresholds.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := gen.Bytes("thresholds.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatal("thresholds.yaml differs from the repository")
	}
	if gen.ConfigVersion() != strings.Repeat("0", 40) {
		t.Fatalf("configuration version %s", gen.ConfigVersion())
	}
	settings := gen.Settings()
	if settings.TokenContextEnabled || settings.TelegramToken.Reveal() != "" || settings.GatewayKey.Reveal() != "" {
		t.Fatal("operator settings reached the test configuration")
	}
	if !strings.HasPrefix(settings.CodexAuthPath, settings.DataDir) {
		t.Fatalf("sign-in path %s", settings.CodexAuthPath)
	}
	if _, err := os.Stat(settings.DataDir); err != nil {
		t.Fatal(err)
	}
}

func TestGenerationIgnoresOperatorVariables(t *testing.T) {
	t.Setenv("TANK_TELEGRAM_TOKEN", "FAKE-operator")
	t.Setenv("TANK_DB_PASSWORD", "FAKE-operator")
	settings := Generation(t).Settings()
	if settings.TelegramToken.Reveal() != "" || settings.TankDBPassword.Reveal() != "" {
		t.Fatal("operator settings reached the test configuration")
	}
}

func TestPort_production_databases_are_refused(t *testing.T) {
	for _, raw := range []string{
		"postgresql://postgres:FAKE@172.30.60.2/tank",
		"postgresql://tank:FAKE@postgres:5432/oma",
		"host=172.30.60.2 dbname=tank_replay user=postgres",
		"postgresql://postgres:FAKE@172.30.60.2/",
		"postgresql://postgres:FAKE@172.30.60.2:bad/tank_test",
	} {
		err := checkPostgresURL(raw)
		if err == nil {
			t.Errorf("%s is accepted", raw)
			continue
		}
		if strings.Contains(err.Error(), "FAKE") {
			t.Errorf("the refusal shows the password: %v", err)
		}
	}
}

func TestPort_dedicated_test_database_is_accepted(t *testing.T) {
	for _, raw := range []string{
		"postgresql://postgres:FAKE@172.30.60.2/tank_test_tank-ops",
		"host=172.30.60.2 dbname=tank_test_e2e user=postgres",
	} {
		if err := checkPostgresURL(raw); err != nil {
			t.Error(err)
		}
	}
}

func TestDatabaseURLKeepsTheServer(t *testing.T) {
	for _, raw := range []string{
		"postgresql://postgres:FAKE@127.0.0.1:25442/tank_test?application_name=tests",
		"postgres://postgres:FAKE@127.0.0.1:25442/?dbname=tank_test&application_name=tests",
		"host=127.0.0.1 port=25442 user=postgres password=FAKE dbname=tank_test application_name=tests",
	} {
		same, err := databaseURL(raw, "tank_test_a", "", "")
		if err != nil {
			t.Fatal(err)
		}
		checkParsed(t, same, "tank_test_a", "postgres", "FAKE")
		agent, err := databaseURL(raw, "tank_test_a", agentRole, "secret")
		if err != nil {
			t.Fatal(err)
		}
		checkParsed(t, agent, "tank_test_a", agentRole, "secret")
	}
}

func checkParsed(t *testing.T, raw, database, user, password string) {
	t.Helper()
	parsed, err := pgx.ParseConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Host != "127.0.0.1" || parsed.Port != 25442 || parsed.Database != database || parsed.User != user ||
		parsed.Password != password || parsed.RuntimeParams["application_name"] != "tests" {
		t.Fatalf("server %s:%d database %s user %s", parsed.Host, parsed.Port, parsed.Database, parsed.User)
	}
}

func TestClickHouseURLMustBeADedicatedLoopbackService(t *testing.T) {
	for _, raw := range []string{"http://user:FAKE@127.0.0.1:28123", "http://localhost:8123/"} {
		if err := checkClickHouseURL(raw); err != nil {
			t.Error(err)
		}
	}
	for _, raw := range []string{
		"http://tank:FAKE@clickhouse:8123", "http://172.30.60.4:8123", "tcp://127.0.0.1:9000", "http://127.0.0.1:8123/mkt",
		"http://127.0.0.1:8123/?database=mkt", "http://user:FAKE@127.0.0.1:bad",
	} {
		err := checkClickHouseURL(raw)
		if err == nil {
			t.Errorf("%s is accepted", raw)
			continue
		}
		if strings.Contains(err.Error(), "FAKE") {
			t.Errorf("the refusal shows the password: %v", err)
		}
	}
}

func TestMissingServiceVariablesFailTheTest(t *testing.T) {
	t.Setenv(postgresVariable, "")
	t.Setenv(clickhouseVariable, "")
	for name, open := range map[string]func(t testing.TB){
		postgresVariable:   func(t testing.TB) { ignore[*store.Store](Postgres(t)) },
		clickhouseVariable: func(t testing.TB) { ignore[*clickhouse.Client](ClickHouse(t)) },
	} {
		if failure := observe(t, open); failure != name+" is not set; load test.env before integration tests" {
			t.Errorf("failure %q", failure)
		}
	}
}

func TestTemplateFingerprintIsStable(t *testing.T) {
	first, err := templateFingerprint()
	if err != nil {
		t.Fatal(err)
	}
	second, err := templateFingerprint()
	if err != nil {
		t.Fatal(err)
	}
	if first != second || len(first) != 64 {
		t.Fatalf("fingerprints %s and %s", first, second)
	}
}

func TestUniqueNamesDoNotRepeat(t *testing.T) {
	seen := map[string]bool{}
	for range 1000 {
		name := uniqueHex()
		if seen[name] || len(name) != 32 {
			t.Fatalf("name %s", name)
		}
		seen[name] = true
	}
}

func TestRoundTripFuncCanFailARequest(t *testing.T) {
	refused := errors.New("refused")
	client := &http.Client{Transport: RoundTripFunc(func(*http.Request) (*http.Response, error) { return nil, refused })}
	req, err := http.NewRequestWithContext(context.WithoutCancel(Context(t)), http.MethodGet, "https://example.com", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err == nil {
		_ = resp.Body.Close()
	}
	var wrapped *url.Error
	if !errors.As(err, &wrapped) || !errors.Is(err, refused) {
		t.Fatalf("error %v", err)
	}
}

func ignore[T any](T) {}

func readAll(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}
