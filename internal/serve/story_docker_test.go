//go:build docker

package serve_test

import (
	"cmp"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	adminSecret = "FAKE-admin-password"
	agentSecret = "FAKE-agent-password"
	labels      = "label=org.tank.sandbox.session"
)

func docker(t testing.TB, args ...string) string {
	t.Helper()
	output, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s: %v\n%s", args[0], err, output)
	}
	return strings.TrimSpace(string(output))
}

func dockerLater(t testing.TB, args ...string) {
	t.Helper()
	t.Cleanup(func() {
		if output, err := exec.Command("docker", args...).CombinedOutput(); err != nil {
			t.Errorf("docker %s: %v\n%s", args[0], err, output)
		}
	})
}

func unique(kind string) string {
	id := clock.SystemIDs{Clock: clock.System{}}.NewID("T")
	return sandboxName + "-" + kind + "-" + strings.ToLower(id[len(id)-10:])
}

func published(t testing.TB, name, port string) string {
	t.Helper()
	address, _, _ := strings.Cut(docker(t, "port", name, port), "\n")
	return address
}

func server(t *testing.T, network string) (name, service string) {
	t.Helper()
	name = unique("pg")
	dockerLater(t, "rm", "-f", "-v", name)
	docker(t, "run", "-d", "--name", name, "--network", network, "--network-alias", "postgres",
		"-p", "127.0.0.1::5432", "-e", "POSTGRES_PASSWORD="+adminSecret, "-e", "POSTGRES_DB=tank_test_admin", "postgres:16-bookworm")
	t.Setenv("TANK_TEST_DATABASE_URL", "postgresql://postgres:"+adminSecret+"@"+published(t, name, "5432/tcp")+"/tank_test_admin")
	testkit.Eventually(t, 2*time.Minute, func() bool {
		return exec.Command("docker", "exec", name, "pg_isready", "-h", "127.0.0.1", "-U", "postgres").Run() == nil
	})
	service = testkit.PostgresURL(t)
	psql(t, name, `ALTER ROLE tank_agent PASSWORD '`+agentSecret+`';`)
	return name, service
}

func psql(t *testing.T, server, statement string) {
	t.Helper()
	run := exec.Command("docker", "exec", "-i", server, "psql", "-U", "postgres", "-d", "tank_test_admin", "-v", "ON_ERROR_STOP=1")
	run.Stdin = strings.NewReader(statement)
	if output, err := run.CombinedOutput(); err != nil {
		t.Fatalf("psql: %v\n%s", err, output)
	}
}

func postgres(t *testing.T, network string) string {
	t.Helper()
	name, service := server(t, network)
	template, err := pgx.ParseConfig(service)
	must(t, err)
	psql(t, name, `CREATE DATABASE tank OWNER tank TEMPLATE `+template.Database+`;`)
	return strings.Replace(service, "/"+template.Database, "/tank", 1)
}

func clickhouse(t *testing.T, network string) string {
	t.Helper()
	name, root := unique("ch"), testkit.RepoRoot(t)
	dockerLater(t, "rm", "-f", "-v", name)
	docker(t, "run", "-d", "--name", name, "--network", network, "--network-alias", "clickhouse", "-p", "127.0.0.1::8123",
		"-e", "CLICKHOUSE_USER=tank", "-e", "CLICKHOUSE_PASSWORD="+adminSecret, "-e", "CLICKHOUSE_DEFAULT_ACCESS_MANAGEMENT=1",
		"-e", "TANK_DB_PASSWORD="+adminSecret, "-e", "TANK_AGENT_DB_PASSWORD="+agentSecret,
		"-v", root+"/deploy/clickhouse/initdb/10-tank-agent.sh:/tank-agent.sh:ro",
		"-v", root+"/internal/marketdb/clickhouse.sql:/clickhouse.sql:ro", "clickhouse/clickhouse-server:25.8")
	query := func(arguments ...string) *exec.Cmd {
		return exec.Command("docker", append([]string{"exec", name, "clickhouse-client", "--user", "tank", "--password", adminSecret}, arguments...)...)
	}
	testkit.Eventually(t, 2*time.Minute, func() bool { return query("--query", "SELECT 1").Run() == nil })
	docker(t, "exec", name, "bash", "/tank-agent.sh")
	subnet := docker(t, "network", "inspect", "-f", "{{(index .IPAM.Config 0).Subnet}}", network)
	for _, arguments := range [][]string{
		{"--query", "ALTER USER tank_agent HOST IP '" + subnet + "'"},
		{"--queries-file", "/clickhouse.sql"},
	} {
		if output, err := query(arguments...).CombinedOutput(); err != nil {
			t.Fatalf("clickhouse: %v\n%s", err, output)
		}
	}
	return "http://tank:" + adminSecret + "@" + published(t, name, "8123/tcp")
}

func sandboxImage() string {
	return cmp.Or(os.Getenv("TANK_TEST_SANDBOX_IMAGE"), "tankgo-agent-sandbox-test")
}

func newDockerWorld(t *testing.T) *world {
	t.Helper()
	return dockerWorld(t, postgres)
}

func dockerWorld(t *testing.T, start func(t *testing.T, network string) string) *world {
	t.Helper()
	network := unique("net")
	docker(t, "network", "create", network)
	dockerLater(t, "network", "rm", network)
	database, market := start(t, network), clickhouse(t, network)
	w := newWorld(t, database, market, "")
	w.settings["TANK_SANDBOX_IMAGE"], w.settings["TANK_SANDBOX_NETWORK"] = sandboxImage(), network
	w.settings["TANK_AGENT_DB_PASSWORD"] = agentSecret
	t.Cleanup(func() {
		for id := range strings.FieldsSeq(docker(t, "ps", "-aq", "--filter", labels, "--filter", "network="+network)) {
			docker(t, "rm", "-f", "-v", id)
		}
	})
	return w
}

type service struct {
	w       *world
	process *process
	kills   int
}

func (s *service) until(what string, ok func() bool) {
	s.w.t.Helper()
	s.w.until(what, func() bool {
		select {
		case name := <-s.w.hit:
			s.w.t.Logf("kill at %s", name)
			s.process.kill()
			s.kills++
			s.process = s.w.start()
		default:
		}
		if s.process.ended() {
			s.w.t.Fatalf("the service ended while waiting for %s", what)
		}
		return ok()
	})
}

func (s *service) decided(kind string) {
	s.w.t.Helper()
	s.until("the decision of the "+kind+" turn", func() bool {
		return s.w.text(`SELECT count(*) FROM agent_messages i JOIN decisions d ON d.session_id = i.session_id AND d.news_key = i.dedup_key
JOIN agent_sessions s ON s.session_id = i.session_id
WHERE i.kind = 'INPUT' AND i.content->'payload'->>'kind' = $1 AND s.turn_started_at IS NULL`, kind) == "1"
	})
}

func (w *world) story() *service {
	w.t.Helper()
	s := &service{w: w, process: w.start()}
	s.until("the first read of the feed", func() bool {
		return w.text(`SELECT count(*) FROM feeds WHERE last_ok_at IS NOT NULL`) == "2"
	})
	w.publish(company, "Uniswap launches a fee switch", "Uniswap launches a fee switch for the UNI token.")
	s.until("the alert", func() bool {
		return w.text(`SELECT count(*) FROM telegram_messages WHERE kind = 'ALERT' AND status = 'SENT'`) == "1"
	})
	s.decided("NEW_ITEM")
	w.publish(paper, "Uniswap fee switch is confirmed", "Uniswap confirms the launch of the fee switch for the UNI token.")
	s.until("the second item", func() bool { return w.text(`SELECT count(*) FROM items WHERE status = 'DONE'`) == "2" })
	s.until("the date", func() bool { return w.text(`SELECT count(*) FROM milestones WHERE status = 'FIRED'`) == "1" })
	s.decided("MILESTONE")
	alerts := w.messages(alertsChat)
	w.reply(alerts[len(alerts)-1].id, "Is the switch live?")
	s.until("the answer", func() bool {
		return w.text(`SELECT count(*) FROM telegram_messages WHERE dedup_key LIKE 'answer:%' AND status = 'SENT'`) == "1"
	})
	return s
}

func (w *world) settled() {
	w.t.Helper()
	w.is("2", `SELECT count(*) FROM items WHERE status <> 'EVIDENCE'`)
	w.is("2", `SELECT count(*) FROM items WHERE status = 'DONE'`)
	w.is("1", `SELECT count(*) FROM events`)
	w.is("1", `SELECT count(*) FROM agent_sessions`)
	w.is("2", `SELECT count(*) FROM items JOIN agent_sessions USING (session_id, event_id)`)
	w.is("3 1", `SELECT count(*) || ' ' || count(*) FILTER (WHERE send) FROM decisions`)
	w.is("1", `SELECT count(*) FROM milestones`)
	w.is("1", `SELECT count(*) FROM token_analyses`)
	w.is("Uniswap switches the protocol fee on.", `SELECT statement FROM events`)
	w.is("ITEM_ADDED MILESTONE NEW_ITEM USER_QUESTION",
		`SELECT string_agg(content->'payload'->>'kind', ' ' ORDER BY content->'payload'->>'kind' COLLATE "C") FROM agent_messages WHERE kind = 'INPUT'`)
	w.is("0", `SELECT count(*) FROM (SELECT 1 FROM agent_messages WHERE kind = 'TOOL_RESULT' GROUP BY call_id HAVING count(*) > 1) twice`)
	w.is("0", `SELECT count(*) FROM agent_messages, json_array_elements(content->'content_blocks') b WHERE kind = 'ASSISTANT'
AND b->>'type' = 'function_tool_call' AND NOT EXISTS (SELECT 1 FROM agent_messages r WHERE r.kind = 'TOOL_RESULT'
  AND r.call_id = b->'function_tool_call'->>'call_id')`)
	w.is("1", `SELECT count(*) FROM telegram_messages m JOIN decisions d USING (decision_id) WHERE m.kind = 'ALERT' AND d.send`)
	w.is("1", `SELECT count(*) FROM telegram_messages WHERE kind = 'ANSWER'`)
	w.is("2", `SELECT count(*) FROM telegram_messages WHERE kind = 'ITEM'`)
	w.is("1", `SELECT count(*) FROM telegram_messages WHERE direction = 'IN'`)
	read := w.text(`SELECT content->>'text' FROM agent_messages WHERE kind = 'TOOL_RESULT' AND tool = 'bash' AND tool_status = 'OK' ORDER BY seq LIMIT 1`)
	if !strings.Contains(read, "news 1\nstory Uniswap ") || !strings.Contains(read, "klines 0") {
		w.t.Errorf("the script read %q", read)
	}
	w.sound()
}

func TestNewsBecomesAnAlertAndAnAnswer(t *testing.T) {
	w := newDockerWorld(t)
	s := w.story()
	s.process.stop()
	w.settled()
	if sent := w.messages(alertsChat); len(sent) != 2 {
		t.Errorf("the alerts chat got %d messages: %+v", len(sent), sent)
	}
}

func TestKilledAtEveryStep(t *testing.T) {
	w := newDockerWorld(t)
	steps := []string{
		"feed:" + company, "classify:relevant", "firecrawl", "sandbox:NEW_ITEM", "send:alert", "feed:" + paper, "classify:same_event", "question shown", "question stored", "send:answer",
	}
	for kind, tools := range plans {
		for _, tool := range tools {
			steps = append(steps, "model:"+kind+":"+tool)
		}
	}
	steps = append(steps, "model:QUESTION:final")
	w.arm(steps...)
	s := w.story()
	s.process.stop()
	w.settled()
	if len(w.traps) > 0 {
		t.Errorf("never reached: %v", w.traps)
	}
	if s.kills != len(steps) {
		t.Errorf("%d kills for %d steps", s.kills, len(steps))
	}
	sent := map[string]int{}
	for _, m := range w.messages(alertsChat) {
		sent[w.sending(m.body)]++
	}
	if len(sent) != 2 || sent["alert"] != 2 || sent["answer"] != 2 {
		t.Errorf("a message whose sending was killed is sent once more, the alerts chat got %v", sent)
	}
	t.Logf("%d kills: %v", s.kills, w.sprung)
}

func TestWhatWaitedIsSentOnceAfterARestart(t *testing.T) {
	w := newDockerWorld(t)
	var closed atomic.Bool
	closed.Store(true)
	w.web = func(out http.ResponseWriter, req *http.Request, host string) bool {
		sending := host == "api.telegram.org" && strings.HasPrefix(path.Base(req.URL.Path), "send")
		if !closed.Load() || !sending && host != codexHost {
			return false
		}
		http.Error(out, `{"ok":false}`, http.StatusBadGateway)
		return true
	}
	p := w.start()
	w.until("the first read of the feeds", func() bool {
		return w.text(`SELECT count(*) FROM feeds WHERE last_ok_at IS NOT NULL`) == "2"
	})
	w.publish(company, "Uniswap launches a fee switch", "Uniswap launches a fee switch for the UNI token.")
	w.until("the input", func() bool { return w.text(`SELECT count(*) FROM agent_messages WHERE kind = 'INPUT'`) == "1" })
	w.until("the Ops card", func() bool { return w.text(`SELECT count(*) FROM telegram_messages WHERE kind = 'ITEM'`) == "1" })
	reads := w.called(company)
	w.until("more reads of the feed", func() bool { return w.called(company) > reads+2 })
	p.stop()
	w.is("0", `SELECT count(*) FROM agent_messages WHERE kind <> 'INPUT'`)
	w.is("PENDING", `SELECT string_agg(DISTINCT status, ' ') FROM telegram_messages WHERE kind = 'ITEM'`)
	if len(w.messages(alertsChat))+len(w.messages(opsChat)) != 0 {
		t.Error("a message came through a closed Telegram")
	}
	closed.Store(false)
	p = w.start()
	w.until("the alert", func() bool {
		return w.text(`SELECT count(*) FROM telegram_messages WHERE status = 'SENT' AND kind IN ('ALERT', 'ITEM')`) == "2" &&
			w.text(`SELECT count(*) FROM agent_sessions WHERE turn_started_at IS NULL`) == "1"
	})
	p.stop()
	if alerts := w.messages(alertsChat); len(alerts) != 1 {
		t.Errorf("sent %d alerts", len(alerts))
	}
	w.is(strconv.Itoa(len(w.messages(opsChat))), `SELECT count(*) FROM telegram_messages WHERE status = 'SENT' AND kind IN ('ITEM', 'NOTICE')`)
}

func TestDoctorLooksInsideTheSandbox(t *testing.T) {
	w := newDockerWorld(t)
	text, _ := w.output("doctor")
	for _, name := range []string{
		"registry_rows", "calibration", "codex_auth_file_present", "firecrawl_api_key", "user_agent_contact", "database", "schema",
		"clickhouse", "clickhouse_schema", "capture", "sandbox", "sandbox_start", "sandbox_database", "sandbox_clickhouse",
	} {
		if !strings.Contains(text, `"check": "`+name+"\",\n      \"ok\": true") {
			t.Errorf("%s is not ready", name)
		}
	}
	if t.Failed() {
		t.Log(text)
	}
	if left := docker(t, "ps", "-aq", "--filter", labels, "--filter", "network="+w.settings["TANK_SANDBOX_NETWORK"]); left != "" {
		t.Errorf("doctor left the container %s", left)
	}
}

func TestAFreshReplayReadsItsOwnDatabase(t *testing.T) {
	w := newDockerWorld(t)
	w.replaying = true
	w.settings["TANK_REPLAY_AGENT_DB_PASSWORD"] = agentSecret
	template := testkit.PostgresURL(t)
	loaded, err := pgx.ParseConfig(template)
	must(t, err)
	admin, err := pgx.Connect(testkit.Context(t), os.Getenv("TANK_TEST_DATABASE_URL"))
	must(t, err)
	defer func() { _ = admin.Close(testkit.Context(t)) }()
	for _, sql := range []string{
		`CREATE DATABASE tank_replay OWNER tank TEMPLATE ` + loaded.Database,
		`ALTER ROLE tank_replay_agent PASSWORD '` + agentSecret + `'`,
	} {
		_, err := admin.Exec(testkit.Context(t), sql)
		must(t, err)
	}
	shown, code := w.output("replay", w.replayCase(), "--database-url", strings.Replace(template, "/"+loaded.Database, "/tank_replay", 1))
	if code != 0 || !strings.Contains(shown, `"COMPLETED"`) {
		t.Fatalf("exit %d\n%s\n%s", code, shown, w.seen())
	}
	if !strings.Contains(w.seen(), "news 1 as tank_replay_agent") {
		t.Errorf("the script read\n%s", w.seen())
	}
	if n := w.called("api.telegram.org"); n != 0 {
		t.Errorf("the replay called Telegram %d times", n)
	}
	w.is("0", `SELECT count(*) FROM items`)
	if left := docker(t, "ps", "-aq", "--filter", labels, "--filter", "network="+w.settings["TANK_SANDBOX_NETWORK"]); left != "" {
		t.Errorf("left behind: %s", left)
	}
	w.sound()
}

func TestADryRunListsWhatWouldBeSent(t *testing.T) {
	w := dockerWorld(t, func(t *testing.T, network string) string {
		_, service := server(t, network)
		return service
	})
	articles, list := filepath.Join(w.folder, "articles.jsonl"), filepath.Join(w.folder, "list.md")
	must(t, os.WriteFile(articles, []byte(`{"case":"fees","source_id":"S21","external_id":"a","url":"https://tether.io/news/fee","title":"Uniswap launches a fee switch","body":"Uniswap launches a fee switch for the UNI token.","observed_at":"2026-03-01T12:00:00Z","card_before":true}
{"case":"fees","source_id":"S33","external_id":"b","title":"Uniswap fee switch is confirmed","body":"Uniswap confirms the launch of the fee switch for the UNI token.","observed_at":"2026-03-03T09:00:00Z"}
{"source_id":"S21","external_id":"c","title":"Uniswap launches a fee switch","body":"Uniswap launches a fee switch for the UNI token.","observed_at":"2026-02-10T08:00:00Z"}
`), 0o600))
	address := os.Getenv("TANK_TEST_DATABASE_URL")
	shown, code := w.output("dry-run", "decide", "--server-url", address, "--items", articles, "--out", list, "--parallel", "2")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, shown, w.seen())
	}
	raw, err := os.ReadFile(list)
	must(t, err)
	for _, want := range []string{
		"- Card before: yes\n- **Would send**:\n  > Uniswap switched the protocol fee on", "- Source: <https://tether.io/news/fee>",
		"- **Would not send**: Nothing in it is new.", "- 3 articles, 1 with a card before\n- 2 would be sent, 1 would not be sent, 0 without a decision",
	} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("the list has no %q:\n%s", want, raw)
		}
	}
	for _, want := range []string{
		"This is a rehearsal. Now it is 2026-03-01 12:00 UTC.", "This is a rehearsal. Now it is 2026-02-10 08:0", "until 2026-03-01 12:3",
		"until 2026-03-03 09:", "until 2026-02-10 08:3", "Ignore what is dated after 2026-03-01 12:0",
	} {
		if !strings.Contains(w.requested(), want) {
			t.Errorf("the model was not told %q", want)
		}
	}
	if seen := w.seen(); !strings.Contains(seen, "news 1\nstory Uniswap ") || strings.Contains(seen, "news 2") || strings.Contains(seen, "news 3") {
		t.Errorf("the scripts read\n%s", seen)
	}
	if n := w.called("api.telegram.org"); n != 0 {
		t.Errorf("the dry run called Telegram %d times", n)
	}
	w.is("0", `SELECT count(*) FROM pg_database WHERE datname LIKE 'tank_dry_run_%'`)
	if left := docker(t, "ps", "-aq", "--filter", labels, "--filter", "network="+w.settings["TANK_SANDBOX_NETWORK"]); left != "" {
		t.Errorf("left behind: %s", left)
	}
	w.sound()
}

func TestADryRunRefusesTheServerOfTank(t *testing.T) {
	w := newDockerWorld(t)
	articles := filepath.Join(w.folder, "articles.jsonl")
	must(t, os.WriteFile(articles, []byte(`{"source_id":"S21","external_id":"a","title":"News","observed_at":"2026-03-01T12:00:00Z"}`), 0o600))
	text, code := w.output("dry-run", "route", "--server-url", os.Getenv("TANK_TEST_DATABASE_URL"), "--items", articles,
		"--out", filepath.Join(w.folder, "groups.jsonl"))
	if code != 1 || !strings.Contains(text, "The server holds the database tank") {
		t.Errorf("exit %d\n%s", code, text)
	}
}
