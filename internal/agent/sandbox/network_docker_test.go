//go:build docker

package sandbox_test

import (
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	adminSecret  = "FAKE-admin-password"
	replaySecret = "FAKE-replay-password"
)

func published(t testing.TB, name, port string) string {
	t.Helper()
	address, _, _ := strings.Cut(docker(t, "port", name, port), "\n")
	return address
}

func postgres(t *testing.T, network string) string {
	t.Helper()
	name := uniqueName("pg")
	dockerLater(t, "rm", "-f", "-v", name)
	docker(t, "run", "-d", "--name", name, "--network", network, "--network-alias", "postgres",
		"-p", "127.0.0.1::5432", "-e", "POSTGRES_PASSWORD="+adminSecret, "-e", "POSTGRES_DB=tank_test_admin", "postgres:16-bookworm")
	t.Setenv("TANK_TEST_DATABASE_URL", "postgresql://postgres:"+adminSecret+"@"+published(t, name, "5432/tcp")+"/tank_test_admin")
	testkit.Eventually(t, 2*time.Minute, func() bool {
		return exec.Command("docker", "exec", name, "pg_isready", "-h", "127.0.0.1", "-U", "postgres").Run() == nil
	})
	loaded, err := pgx.ParseConfig(testkit.PostgresURL(t))
	if err != nil {
		t.Fatal(err)
	}
	psql(t, name, `CREATE DATABASE tank OWNER tank TEMPLATE `+loaded.Database+`;
CREATE DATABASE tank_replay OWNER tank TEMPLATE `+loaded.Database+`;
ALTER ROLE tank_agent PASSWORD '`+agentSecret+`';
ALTER ROLE tank_replay_agent PASSWORD '`+replaySecret+`';
ALTER ROLE tank_agent SET default_transaction_read_only = on;
ALTER ROLE tank_replay_agent SET default_transaction_read_only = on;
REVOKE CONNECT ON DATABASE tank FROM PUBLIC;
REVOKE CONNECT ON DATABASE tank_replay FROM PUBLIC;
GRANT CONNECT ON DATABASE tank TO tank, tank_agent;
GRANT CONNECT ON DATABASE tank_replay TO tank, tank_replay_agent;`)
	return name
}

func psql(t testing.TB, name, script string) string {
	t.Helper()
	command := exec.Command("docker", "exec", "-i", name, "psql", "-U", "postgres", "-d", "tank_test_admin", "-v", "ON_ERROR_STOP=1", "-At")
	command.Stdin = strings.NewReader(script)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("psql: %v\n%s", err, output)
	}
	return strings.TrimSpace(string(output))
}

func clickhouse(t *testing.T, network string) string {
	t.Helper()
	name := uniqueName("ch")
	dockerLater(t, "rm", "-f", "-v", name)
	docker(t, "run", "-d", "--name", name, "--network", network, "--network-alias", "clickhouse", "-p", "127.0.0.1::8123",
		"-e", "CLICKHOUSE_USER=tank", "-e", "CLICKHOUSE_PASSWORD="+adminSecret, "-e", "CLICKHOUSE_DEFAULT_ACCESS_MANAGEMENT=1",
		"-e", "TANK_DB_PASSWORD="+adminSecret, "-e", "TANK_AGENT_DB_PASSWORD="+agentSecret,
		"-v", testRoot()+"/deploy/clickhouse/initdb/10-tank-agent.sh:/tank-agent.sh:ro",
		"-v", testRoot()+"/internal/marketdb/clickhouse.sql:/clickhouse.sql:ro", "clickhouse/clickhouse-server:25.8")
	query := func(arguments ...string) *exec.Cmd {
		return exec.Command("docker", append([]string{"exec", name, "clickhouse-client", "--user", "tank", "--password", adminSecret}, arguments...)...)
	}
	testkit.Eventually(t, 2*time.Minute, func() bool { return query("--query", "SELECT 1").Run() == nil })
	docker(t, "exec", name, "bash", "/tank-agent.sh")
	subnet := docker(t, "network", "inspect", "-f", "{{(index .IPAM.Config 0).Subnet}}", network)
	for _, arguments := range [][]string{
		{"--query", "ALTER USER tank_agent HOST IP '172.30.60.10', IP '" + subnet + "'"},
		{"--queries-file", "/clickhouse.sql"},
	} {
		if output, err := query(arguments...).CombinedOutput(); err != nil {
			t.Fatalf("clickhouse: %v\n%s", err, output)
		}
	}
	return name
}

const postgresScript = `cat > db.py <<'PY'
import os, psycopg
url = os.environ["TANK_DB_URL"]
with psycopg.connect(url) as c:
    print(c.execute("SELECT current_user, current_database(), current_setting('search_path')").fetchone())
    print(c.execute("SELECT count(*) FROM items").fetchone())
for statement in ["INSERT INTO events DEFAULT VALUES", "UPDATE items SET status = 'NEW'", "DELETE FROM cards", "TRUNCATE calls",
                  "CREATE TABLE mine (a int)", "SELECT * FROM agent_messages", "SELECT * FROM telegram_messages"]:
    for writable in (False, True):
        try:
            with psycopg.connect(url, autocommit=True) as c:
                if writable:
                    c.execute("SET default_transaction_read_only = off")
                c.execute(statement)
                print("ACCEPTED", statement)
        except psycopg.Error as error:
            print(type(error).__name__, end=" ")
    print()
PY
python3 db.py`

func TestDatabasesAreReadOnlyInside(t *testing.T) {
	base := newSetup(t, nil)
	postgres(t, base.network)
	clickhouse(t, base.network)
	s := base.start(t)
	box := open(t, s, session(t), contracts.SessionFiles{})
	refused := "ReadOnlySqlTransaction InsufficientPrivilege \n"
	prints(t, box, postgresScript, "('tank_agent', 'tank', 'tank,public')\n(0,)\n"+strings.Repeat(refused, 5)+
		"InsufficientPrivilege InsufficientPrivilege \nInsufficientPrivilege InsufficientPrivilege")
	prints(t, box, `psql "$TANK_DB_URL" -Atc 'SELECT current_user'`, "tank_agent")
	if got := run(t, box, `psql "$TANK_DB_URL" -c 'CREATE TEMP TABLE mine (a int)'`); got.ExitCode == 0 || !strings.Contains(got.Output, "read-only transaction") {
		t.Errorf("got %+v", got)
	}
	if got := run(t, box, `psql "${TANK_DB_URL/\/tank\?/\/tank_replay\?}" -c 'SELECT 1'`); got.ExitCode == 0 || !strings.Contains(got.Output, "permission denied for database") {
		t.Errorf("got %+v", got)
	}

	market := `cat > ch.py <<'PY'
import os, sys, urllib.parse, httpx
password = urllib.parse.unquote(urllib.parse.urlsplit(os.environ["TANK_DB_URL"]).password)
for statement in sys.argv[1:]:
    r = httpx.post("http://clickhouse:8123", content=statement, headers={"X-ClickHouse-User": "tank_agent", "X-ClickHouse-Key": password})
    print(r.status_code, r.headers.get("X-ClickHouse-Exception-Code"), r.text.strip() if r.status_code == 200 else "")
PY
python3 ch.py "SELECT count() FROM mkt.klines_1m FINAL" "INSERT INTO mkt.klines_1m (instrument_id) VALUES ('x')" "DROP TABLE mkt.trades" "CREATE TABLE mkt.mine (a Int8) ENGINE = Memory" "ALTER TABLE mkt.trades DELETE WHERE 1" "SET readonly = 0"`
	got := run(t, box, market)
	lines := strings.Split(got.Output, "\n")
	if got.ExitCode != 0 || len(lines) != 6 || lines[0] != "200 None 0" {
		t.Fatalf("got %+v", got)
	}
	for _, line := range lines[1:] {
		if strings.HasPrefix(line, "200") || !strings.HasSuffix(strings.TrimSpace(line), " 164") && !strings.HasSuffix(strings.TrimSpace(line), " 497") {
			t.Errorf("ClickHouse answered %q to a write", line)
		}
	}
}

const listener = `
import http.server, threading
class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b"inside")
for port in (8790, 8791):
    threading.Thread(target=http.server.ThreadingHTTPServer(("0.0.0.0", port), Handler).serve_forever).start()
`

func TestCaptureAndGatewayAreOutOfReach(t *testing.T) {
	base := newSetup(t, nil)
	tankNet := network(t)
	service := uniqueName("service")
	dockerLater(t, "rm", "-f", service)
	docker(t, "run", "-d", "--init", "--name", service, "--network", tankNet, "--network-alias", "tank-capture", "--network-alias", "tank",
		testImage(), "python3", "-c", listener)
	address := docker(t, "inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", service)
	for _, target := range []string{"tank-capture:8791", "tank:8790", address + ":8791"} {
		got := docker(t, "run", "--rm", "--name", uniqueName("probe"), "--network", tankNet, testImage(),
			"curl", "-s", "--retry", "30", "--retry-connrefused", "--retry-delay", "1", "http://"+target+"/")
		if got != "inside" {
			t.Fatalf("the listener is not up at %s: %q", target, got)
		}
	}
	box := open(t, base.start(t), session(t), contracts.SessionFiles{})
	for _, target := range []string{"tank-capture:8791", "tank:8790", address + ":8791", address + ":8790"} {
		if got := run(t, box, "curl -s --max-time 4 http://"+target+"/"); got.ExitCode == 0 || got.Output != "" {
			t.Errorf("%s answered %+v", target, got)
		}
	}
}

func TestReplaySandbox(t *testing.T) {
	connected := network(t)
	closed := newSetup(t, nil)
	closed.network = network(t, "--internal")
	database := postgres(t, connected)
	docker(t, "network", "connect", "--alias", "postgres", closed.network, database)
	t.Cleanup(func() { docker(t, "network", "disconnect", "-f", closed.network, database) })
	s := closed.with(variables{"TANK_REPLAY": "true", "TANK_REPLAY_AGENT_DB_PASSWORD": replaySecret}).start(t)
	for _, tool := range s.Builtins() {
		if tool.Schema.Name == "web_fetch" {
			t.Error("a replay offers web_fetch")
		}
	}
	box := open(t, s, session(t), contracts.SessionFiles{Sheets: map[string]string{"uniswap:UNI": "today"}})
	prints(t, box, `env | grep -c -E 'ETHERSCAN|OPENROUTER' || true; ls token-context 2>/dev/null || true`, "0")
	prints(t, box, `psql "$TANK_DB_URL" -Atc 'SELECT current_user, current_database()' -c 'SELECT count(*) FROM items'`, "tank_replay_agent|tank_replay\n0")
	if got := run(t, box, `psql "$TANK_DB_URL" -c 'SET default_transaction_read_only = off' -c 'DELETE FROM items'`); got.ExitCode == 0 || !strings.Contains(got.Output, "permission denied") {
		t.Errorf("got %+v", got)
	}
	if got := run(t, box, `psql "${TANK_DB_URL/\/tank_replay\?/\/tank\?}" -c 'SELECT 1'`); got.ExitCode == 0 || !strings.Contains(got.Output, "permission denied for database") {
		t.Errorf("got %+v", got)
	}
	for _, target := range []string{"https://1.1.1.1/", "https://example.com/", "http://clickhouse:8123/"} {
		if got := run(t, box, "curl -s --max-time 4 "+target); got.ExitCode == 0 {
			t.Errorf("%s answered in a replay", target)
		}
	}
}
