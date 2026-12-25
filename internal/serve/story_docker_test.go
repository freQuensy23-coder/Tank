//go:build docker

package serve_test

import (
	"cmp"
	"net/http"
	"os"
	"os/exec"
	"path"
	"slices"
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

func postgres(t *testing.T, network string) string {
	t.Helper()
	name := unique("pg")
	dockerLater(t, "rm", "-f", "-v", name)
	docker(t, "run", "-d", "--name", name, "--network", network, "--network-alias", "postgres",
		"-p", "127.0.0.1::5432", "-e", "POSTGRES_PASSWORD="+adminSecret, "-e", "POSTGRES_DB=tank_test_admin", "postgres:16-bookworm")
	t.Setenv("TANK_TEST_DATABASE_URL", "postgresql://postgres:"+adminSecret+"@"+published(t, name, "5432/tcp")+"/tank_test_admin")
	testkit.Eventually(t, 2*time.Minute, func() bool {
		return exec.Command("docker", "exec", name, "pg_isready", "-h", "127.0.0.1", "-U", "postgres").Run() == nil
	})
	service := testkit.PostgresURL(t)
	template, err := pgx.ParseConfig(service)
	must(t, err)
	create := exec.Command("docker", "exec", "-i", name, "psql", "-U", "postgres", "-d", "tank_test_admin", "-v", "ON_ERROR_STOP=1")
	create.Stdin = strings.NewReader(`CREATE DATABASE tank OWNER tank TEMPLATE ` + template.Database + `;
ALTER ROLE tank_agent PASSWORD '` + agentSecret + `';`)
	if output, err := create.CombinedOutput(); err != nil {
		t.Fatalf("psql: %v\n%s", err, output)
	}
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
	network := unique("net")
	docker(t, "network", "create", network)
	dockerLater(t, "network", "rm", network)
	database, market := postgres(t, network), clickhouse(t, network)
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

func (s *service) finished(kind string, turns string) {
	s.w.t.Helper()
	s.until("the "+kind+" turn", func() bool {
		return s.w.text(`SELECT count(*) FROM agent_messages i WHERE i.kind = 'INPUT' AND i.content->'payload'->>'kind' = $1 AND EXISTS (
SELECT 1 FROM agent_messages a WHERE a.session_id = i.session_id AND a.seq > i.seq AND a.kind = 'ASSISTANT'
AND NOT EXISTS (SELECT 1 FROM agent_messages c WHERE c.session_id = a.session_id AND c.seq > a.seq))`, kind) == turns
	})
}

func (w *world) story() *service {
	w.t.Helper()
	s := &service{w: w, process: w.start()}
	s.until("the first read of the feed", func() bool {
		return w.text(`SELECT count(*) FROM feeds WHERE last_ok_at IS NOT NULL`) == "2"
	})
	w.publish(company, "Uniswap launches a fee switch", "Uniswap launches a fee switch for the UNI token.")
	s.until("the card", func() bool {
		return w.text(`SELECT count(*) FROM telegram_messages WHERE kind = 'CARD' AND status = 'SENT'`) == "1"
	})
	s.finished("NEW_ITEM", "1")
	s.until("the research report", func() bool {
		return w.text(`SELECT count(*) FROM telegram_messages WHERE dedup_key LIKE 'report:%' AND status = 'SENT'`) == "1"
	})
	s.finished("RESEARCH", "1")
	w.publish(paper, "Uniswap fee switch is confirmed", "Uniswap confirms the launch of the fee switch for the UNI token.")
	s.until("the second item", func() bool { return w.text(`SELECT count(*) FROM items WHERE status = 'DONE'`) == "2" })
	s.until("the watch", func() bool {
		return w.text(`SELECT count(*) FROM watches WHERE kind = 'REVIEW' AND status = 'FIRED'`) == "1"
	})
	s.finished("CONDITION_FIRED", "1")
	cards := w.messages(alertsChat)
	w.reply(cards[len(cards)-1].id, "Is the switch live?")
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
	w.is("2", `SELECT count(*) FROM event_items`)
	w.is("1", `SELECT count(*) FROM cards`)
	w.is("1", `SELECT count(*) FROM watches WHERE kind = 'REVIEW'`)
	w.is("1", `SELECT count(*) FROM token_analyses WHERE decision IS NULL`)
	w.is("CONDITION_FIRED ITEM_ADDED NEW_ITEM RESEARCH USER_QUESTION",
		`SELECT string_agg(content->'payload'->>'kind', ' ' ORDER BY content->'payload'->>'kind' COLLATE "C") FROM agent_messages WHERE kind = 'INPUT'`)
	w.is("0", `SELECT count(*) FROM (SELECT 1 FROM agent_messages WHERE kind = 'TOOL_RESULT' GROUP BY call_id HAVING count(*) > 1) twice`)
	w.is("0", `SELECT count(*) FROM agent_messages, json_array_elements(content->'content_blocks') b WHERE kind = 'ASSISTANT'
AND b->>'type' = 'function_tool_call' AND NOT EXISTS (SELECT 1 FROM agent_messages r WHERE r.kind = 'TOOL_RESULT'
  AND r.call_id = b->'function_tool_call'->>'call_id')`)
	w.is("1", `SELECT count(*) FROM telegram_messages WHERE kind = 'CARD'`)
	w.is("answer:1 report:1", `SELECT string_agg(k || ':' || n, ' ' ORDER BY k) FROM (
SELECT split_part(dedup_key, ':', 1) AS k, count(*) AS n FROM telegram_messages WHERE kind = 'ANSWER' GROUP BY 1) x`)
	w.is("1", `SELECT count(*) FROM telegram_messages r JOIN telegram_messages c ON c.kind = 'CARD' AND c.message_id = r.reply_to
WHERE r.dedup_key LIKE 'report:%' AND r.session_id = (SELECT session_id FROM agent_sessions)`)
	w.is("1", `SELECT count(*) FROM telegram_messages WHERE direction = 'IN'`)
	read := w.text(`SELECT content->>'text' FROM agent_messages WHERE kind = 'TOOL_RESULT' AND tool = 'bash' AND tool_status = 'OK' ORDER BY seq LIMIT 1`)
	if !strings.Contains(read, "news 1\nfact ") || !strings.Contains(read, "klines 0") {
		w.t.Errorf("the script read %q", read)
	}
	w.sound()
}

func TestNewsBecomesACardAndAnAnswer(t *testing.T) {
	w := newDockerWorld(t)
	s := w.story()
	s.process.stop()
	w.settled()
	if sent := w.messages(alertsChat); len(sent) != 3 {
		t.Errorf("the alerts chat got %d messages: %+v", len(sent), sent)
	}
}

func TestKilledAtEveryStep(t *testing.T) {
	w := newDockerWorld(t)
	steps := []string{
		"feed:" + company, "classify:relevant", "firecrawl", "sandbox:NEW_ITEM", "send:card", "send:report", "feed:" + paper, "classify:same_event", "question shown", "question stored", "send:answer",
	}
	for kind, tools := range plans {
		for _, tool := range append(slices.Clone(tools), "final") {
			steps = append(steps, "model:"+kind+":"+tool)
		}
	}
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
	if len(sent) != 3 || sent["card"] != 2 || sent["report"] != 2 || sent["answer"] != 2 {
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
	w.until("the card", func() bool {
		return w.text(`SELECT count(*) FROM telegram_messages WHERE status = 'SENT' AND kind IN ('CARD', 'ITEM')`) == "2"
	})
	p.stop()
	cards := slices.DeleteFunc(w.messages(alertsChat), func(m sentMessage) bool { return w.sending(m.body) != "card" })
	if len(cards) != 1 {
		t.Errorf("sent %d cards", len(cards))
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
