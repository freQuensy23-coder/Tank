//go:build docker && chaos

package serve_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/app"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	chaosName       = "tankgo-tchaos"
	profileVariable = "TANK_E2E_PROFILE"
	keptEntries     = 60
)

func init() {
	childOptions = append(childOptions, func(o *app.Options) {
		path := os.Getenv(clockVarName)
		if path == "" {
			return
		}
		shared, err := openClock(path)
		if err != nil {
			panic(err)
		}
		o.Clock, o.SandboxName = shared, chaosName
		if profile := os.Getenv(profileVariable); profile != "" {
			go writeProfile(profile)
		}
	})
}

func writeProfile(path string) {
	for {
		var memory runtime.MemStats
		runtime.ReadMemStats(&memory)
		_ = os.WriteFile(path, fmt.Appendf(nil, "%d %d %d", runtime.NumGoroutine(), memory.HeapInuse, os.Getpid()), 0o600)
		time.Sleep(time.Second)
	}
}

type proxy struct {
	listener net.Listener
	target   string

	mu      sync.Mutex
	pairs   map[net.Conn]net.Conn
	refuses bool
	silent  bool
}

func newProxy(t *testing.T, target string) *proxy {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	p := &proxy{listener: listener, target: target, pairs: map[net.Conn]net.Conn{}}
	t.Cleanup(func() { _ = listener.Close(); p.cut() })
	go func() {
		for {
			from, err := listener.Accept()
			if err != nil {
				return
			}
			go p.join(from)
		}
	}()
	return p
}

func (p *proxy) address() string { return p.listener.Addr().String() }

func (p *proxy) join(from net.Conn) {
	defer func() { _ = from.Close() }()
	p.mu.Lock()
	refuses := p.refuses
	p.mu.Unlock()
	if refuses {
		return
	}
	to, err := net.DialTimeout("tcp", p.target, 5*time.Second)
	if err != nil {
		return
	}
	defer func() { _ = to.Close() }()
	p.mu.Lock()
	p.pairs[from] = to
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.pairs, from)
		p.mu.Unlock()
	}()
	ended := make(chan struct{}, 2)
	pass := func(out, in net.Conn) {
		buffer := make([]byte, 32<<10)
		for {
			n, err := in.Read(buffer)
			for {
				p.mu.Lock()
				silent := p.silent
				p.mu.Unlock()
				if !silent {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if n > 0 {
				if _, err := out.Write(buffer[:n]); err != nil {
					break
				}
			}
			if err != nil {
				break
			}
		}
		ended <- struct{}{}
	}
	go pass(to, from)
	go pass(from, to)
	<-ended
}

func (p *proxy) cut() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for from, to := range p.pairs {
		_, _ = from.Close(), to.Close()
	}
}

func (p *proxy) refuse(on bool) {
	p.mu.Lock()
	p.refuses = on
	p.mu.Unlock()
	if on {
		p.cut()
	}
}

func (p *proxy) freeze(on bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.silent = on
}

type delivery struct {
	id         int64
	chat       int64
	method     string
	text       string
	ambiguous  bool
	generation int
}

type asked struct {
	update, message int64
	to              int64
}

type storm struct {
	*world
	clock            *sharedClock
	network          string
	postgres, market string
	pgProxy          *proxy
	chProxy          *proxy
	ownDatabase      string
	volume           string
	filler           string

	lock       sync.Mutex
	random     *rand.Rand
	faults     map[string]float64
	kinds      []string
	number     int
	published  map[string][]story
	delivered  []delivery
	questions  []asked
	edits      int
	hurt       map[string]int
	refusals   map[string]int
	generation int

	process *process
	starts  int
	exits   map[string]int
	stopped bool
	waiting sync.WaitGroup
	restart sync.Mutex
}

type story struct {
	number int
	host   string
	title  string
	text   string
	link   string
}

func freePort(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	defer func() { _ = listener.Close() }()
	_, port, err := net.SplitHostPort(listener.Addr().String())
	must(t, err)
	return port
}

func (s *storm) startPostgres(shim, clockFolder string) string {
	t := s.t
	s.postgres = unique("pg")
	s.postgres = strings.Replace(s.postgres, sandboxName, chaosName, 1)
	dockerLater(t, "rm", "-f", "-v", s.postgres)
	port := freePort(t)
	docker(t, "run", "-d", "--name", s.postgres, "--network", s.network, "--network-alias", "postgres",
		"-p", "127.0.0.1:"+port+":5432", "-e", "POSTGRES_PASSWORD="+adminSecret, "-e", "POSTGRES_DB=tank_test_admin",
		"-e", "LD_PRELOAD=/chaos-shim/clock.so", "-v", shim+":/chaos-shim:ro", "-v", clockFolder+":/chaos:ro",
		"postgres:16-bookworm", "-c", "max_connections=200", "-c", "shared_buffers=256MB")
	t.Setenv("TANK_TEST_DATABASE_URL", "postgresql://postgres:"+adminSecret+"@127.0.0.1:"+port+"/tank_test_admin")
	s.postgresUp()
	service := testkit.PostgresURL(t)
	template, err := pgx.ParseConfig(service)
	must(t, err)
	create := exec.Command("docker", "exec", "-i", s.postgres, "psql", "-U", "postgres", "-d", "tank_test_admin", "-v", "ON_ERROR_STOP=1")
	create.Stdin = strings.NewReader(`CREATE DATABASE tank OWNER tank TEMPLATE ` + template.Database + `;
ALTER ROLE tank_agent PASSWORD '` + agentSecret + `';`)
	if output, err := create.CombinedOutput(); err != nil {
		t.Fatalf("psql: %v\n%s", err, output)
	}
	return strings.Replace(service, "/"+template.Database, "/tank", 1)
}

func (s *storm) postgresUp() {
	testkit.Eventually(s.t, 2*time.Minute, func() bool {
		return exec.Command("docker", "exec", s.postgres, "pg_isready", "-h", "127.0.0.1", "-U", "postgres").Run() == nil
	})
}

func (s *storm) startClickHouse() string {
	t, root := s.t, testkit.RepoRoot(s.t)
	s.market = strings.Replace(unique("ch"), sandboxName, chaosName, 1)
	dockerLater(t, "rm", "-f", "-v", s.market)
	port := freePort(t)
	docker(t, "run", "-d", "--name", s.market, "--network", s.network, "--network-alias", "clickhouse", "-p", "127.0.0.1:"+port+":8123",
		"-e", "CLICKHOUSE_USER=tank", "-e", "CLICKHOUSE_PASSWORD="+adminSecret, "-e", "CLICKHOUSE_DEFAULT_ACCESS_MANAGEMENT=1",
		"-v", root+"/internal/marketdb/clickhouse.sql:/clickhouse.sql:ro", "clickhouse/clickhouse-server:25.8")
	s.marketUp()
	docker(t, "exec", s.market, "clickhouse-client", "--user", "tank", "--password", adminSecret, "--queries-file", "/clickhouse.sql")
	return "http://tank:" + adminSecret + "@127.0.0.1:" + port
}

func (s *storm) marketUp() {
	testkit.Eventually(s.t, 2*time.Minute, func() bool {
		return exec.Command("docker", "exec", s.market, "clickhouse-client", "--user", "tank", "--password", adminSecret, "--query", "SELECT 1").Run() == nil
	})
}

func through(t *testing.T, address string, make func(target string) *proxy) (string, *proxy) {
	t.Helper()
	parsed, err := url.Parse(address)
	must(t, err)
	p := make(parsed.Host)
	parsed.Host = p.address()
	return parsed.String(), p
}

func newStorm(t *testing.T, seed uint64, speed int64) *storm {
	t.Helper()
	s := &storm{
		world: &world{t: t}, random: rand.New(rand.NewPCG(seed, 7)), faults: map[string]float64{},
		published: map[string][]story{}, hurt: map[string]int{}, refusals: map[string]int{}, exits: map[string]int{},
	}
	shared, shim := t.TempDir(), t.TempDir()
	must(t, os.Chmod(shared, 0o755))
	must(t, os.Chmod(shim, 0o755))
	if output, err := exec.Command("gcc", "-shared", "-fPIC", "-O2", "-o", filepath.Join(shim, "clock.so"), "testdata/chaosclock.c").CombinedOutput(); err != nil {
		t.Fatalf("gcc: %v\n%s", err, output)
	}
	s.clock = newClock(t, filepath.Join(shared, "clock"), testkit.Now(), speed)
	s.network = strings.Replace(unique("net"), sandboxName, chaosName, 1)
	docker(t, "network", "create", s.network)
	dockerLater(t, "network", "rm", s.network)
	s.ownDatabase = s.startPostgres(shim, shared)
	market := s.startClickHouse()
	s.world = newWorld(t, s.ownDatabase, market, "")
	t.Cleanup(func() {
		for id := range strings.FieldsSeq(docker(t, "ps", "-aq", "--filter", labels, "--filter", "network="+s.network)) {
			docker(t, "rm", "-f", "-v", id)
		}
		if s.volume != "" {
			docker(t, "volume", "rm", "-f", s.volume)
		}
	})
	s.front = http.HandlerFunc(s.serve)
	made := func(target string) *proxy { return newProxy(t, target) }
	s.settings["TANK_DATABASE_URL"], s.pgProxy = through(t, s.ownDatabase, made)
	s.settings["TANK_CLICKHOUSE_URL"], s.chProxy = through(t, market, made)
	s.settings[clockVarName] = filepath.Join(shared, "clock")
	s.settings[profileVariable] = filepath.Join(s.folder, "profile")
	s.settings["TANK_SANDBOX_NETWORK"], s.settings["TANK_AGENT_DB_PASSWORD"] = s.network, agentSecret
	s.settings["TANK_SANDBOX_IMAGE"], s.settings["TANK_SANDBOX_MEMORY_MIB"] = sandboxImage(), "512"
	feeds, err := os.ReadFile(filepath.Join(s.settings["TANK_CONFIG_DIR"], "sources.yaml"))
	must(t, err)
	must(t, os.WriteFile(filepath.Join(s.settings["TANK_CONFIG_DIR"], "sources.yaml"),
		[]byte(strings.ReplaceAll(string(feeds), "interval_s: 1", "interval_s: 300")), 0o600))
	agent := filepath.Join(s.settings["TANK_CONFIG_DIR"], "openma.yaml")
	limits, err := os.ReadFile(agent)
	must(t, err)
	must(t, os.WriteFile(agent, []byte(strings.Replace(string(limits), "max_running_sessions: 2", "max_running_sessions: 4", 1)), 0o600))
	admin, err := pgx.Connect(testkit.Context(t), strings.Replace(os.Getenv("TANK_TEST_DATABASE_URL"), "/tank_test_admin", "/tank", 1))
	must(t, err)
	_, err = admin.Exec(testkit.Context(t), callsTrigger)
	must(t, err)
	must(t, admin.Close(testkit.Context(t)))
	return s
}

const callsTrigger = `CREATE FUNCTION public.planted_calls() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE token text; action text;
BEGIN
  IF NEW.kind = 'PRELIMINARY' THEN RETURN NEW; END IF;
  FOREACH token IN ARRAY NEW.token_ids LOOP
    action := CASE WHEN NEW.version % 3 = 0 THEN 'EXIT' ELSE 'START' END;
    NEW.evidence := jsonb_set(NEW.evidence::jsonb, ARRAY['decisions'], coalesce(NEW.evidence::jsonb->'decisions', '{}') ||
      jsonb_build_object(token, coalesce(NEW.evidence::jsonb->'decisions'->token, '{}') ||
        jsonb_build_object('action', action, 'entry_price', '10', 'invalidation_price', '9', 'actionable', true, 'tracking_ended', false)));
  END LOOP;
  RETURN NEW;
END $$;
GRANT EXECUTE ON FUNCTION public.planted_calls() TO tank;
CREATE TRIGGER planted_calls BEFORE INSERT ON tank.cards FOR EACH ROW EXECUTE FUNCTION public.planted_calls();`

func (s *storm) chance(p float64) bool {
	s.lock.Lock()
	defer s.lock.Unlock()
	return s.random.Float64() < p
}

func (s *storm) pick(n int) int {
	s.lock.Lock()
	defer s.lock.Unlock()
	return s.random.IntN(n)
}

func (s *storm) between(low, high time.Duration) time.Duration {
	return low + time.Duration(s.pick(int(high-low)+1))
}

func (s *storm) hurtBy(share float64, hosts ...string) {
	s.lock.Lock()
	defer s.lock.Unlock()
	if len(hosts) == 0 {
		hosts = []string{"telegram", "updates", "model", "classify", "search", "feed", "article", "capture"}
	}
	for _, host := range hosts {
		s.faults[host] = share
	}
}

func (s *storm) run() {
	s.restart.Lock()
	defer s.restart.Unlock()
	if s.stopped {
		return
	}
	s.starts++
	s.lock.Lock()
	s.generation++
	s.lock.Unlock()
	s.process = s.launch()
	s.waiting.Go(func() { s.watch(s.process) })
}

func (s *storm) launch() *process {
	p := &process{w: s.world, run: s.serveCommand(), done: make(chan struct{})}
	p.log = filepath.Join(s.folder, "serve.log")
	log, err := os.OpenFile(p.log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	must(s.t, err)
	p.run.Stdout, p.run.Stderr = log, log
	must(s.t, p.run.Start())
	go func() {
		p.failed = p.run.Wait()
		_ = log.Close()
		close(p.done)
	}()
	return p
}

func (s *storm) serveCommand() *exec.Cmd {
	if s.volume == "" {
		return s.command("serve")
	}
	args := []string{
		"run", "--rm", "--name", unique("serve"), "--network", "host", "--user", fmt.Sprint(os.Getuid()),
		"-v", "/var/run/docker.sock:/var/run/docker.sock", "-v", s.folder + ":" + s.folder,
		"-v", filepath.Dir(s.settings[clockVarName]) + ":" + filepath.Dir(s.settings[clockVarName]), "-v", os.Args[0] + ":/chaos.test:ro",
		"-v", s.volume + ":" + s.settings["TANK_DATA_DIR"], "-w", s.folder,
	}
	socket, err := os.Stat("/var/run/docker.sock")
	must(s.t, err)
	args = append(args, "--group-add", fmt.Sprint(socket.Sys().(*syscall.Stat_t).Gid))
	made := s.command("serve")
	for _, one := range made.Env {
		args = append(args, "-e", one)
	}
	return exec.Command("docker", append(args, "alpine:latest", "/chaos.test", "serve")...)
}

func (s *storm) smallDisk(size string) {
	s.volume = unique("data")
	docker(s.t, "volume", "create", "--opt", "type=tmpfs", "--opt", "device=tmpfs", "--opt",
		fmt.Sprintf("o=size=%s,uid=%d,gid=%d,mode=0750", size, os.Getuid(), os.Getgid()), s.volume)
	s.filler = unique("fill")
	dockerLater(s.t, "rm", "-f", s.filler)
	docker(s.t, "run", "-d", "--name", s.filler, "--user", fmt.Sprint(os.Getuid()), "-v", s.volume+":/data", "alpine:latest", "sleep", "100000")
	s.settings["TANK_SANDBOX_VOLUME"] = s.volume
	secret, err := os.ReadFile(s.settings["TANK_CODEX_AUTH_PATH"])
	must(s.t, err)
	moved := filepath.Join(s.folder, "codex-of-the-volume")
	must(s.t, os.Mkdir(moved, 0o700))
	s.settings["TANK_CODEX_AUTH_PATH"] = filepath.Join(moved, "auth.json")
	must(s.t, os.WriteFile(s.settings["TANK_CODEX_AUTH_PATH"], secret, 0o600))
}

func (s *storm) flood() string {
	output, _ := exec.Command("docker", "exec", s.filler, "sh", "-c", "dd if=/dev/zero of=/data/filler bs=4k; df /data").CombinedOutput()
	return string(output)
}

func (s *storm) free() { docker(s.t, "exec", s.filler, "rm", "-f", "/data/filler") }

func (s *storm) watch(p *process) {
	<-p.done
	s.lock.Lock()
	s.exits[p.run.ProcessState.String()]++
	s.lock.Unlock()
	time.Sleep(100 * time.Millisecond)
	s.run()
}

func (s *storm) kill() {
	s.restart.Lock()
	defer s.restart.Unlock()
	if s.process != nil {
		_ = s.process.run.Process.Kill()
	}
}

func (s *storm) signal(sig syscall.Signal) *process {
	s.restart.Lock()
	defer s.restart.Unlock()
	_ = s.process.run.Process.Signal(sig)
	return s.process
}

func (s *storm) halt() {
	s.restart.Lock()
	s.stopped = true
	p := s.process
	s.restart.Unlock()
	if p == nil {
		return
	}
	_ = p.run.Process.Signal(syscall.SIGTERM)
	select {
	case <-p.done:
	case <-time.After(time.Minute):
		s.t.Error("the service did not stop within a minute")
		_ = p.run.Process.Kill()
	}
	s.waiting.Wait()
}

func (s *storm) begin() {
	s.t.Helper()
	s.t.Cleanup(func() {
		s.halt()
		if folder := os.Getenv("CHAOS_LOGS"); folder != "" {
			if text, err := os.ReadFile(filepath.Join(s.folder, "serve.log")); err == nil {
				_ = os.WriteFile(filepath.Join(folder, s.t.Name()+".log"), text, 0o600)
			}
		}
	})
	s.run()
	if !s.settle("the first read of the feeds", func() bool {
		return s.read(`SELECT count(*) FROM feeds WHERE last_ok_at IS NOT NULL`) == "2"
	}) {
		text, _ := os.ReadFile(filepath.Join(s.folder, "serve.log"))
		s.t.Fatalf("%s", text[max(0, len(text)-3000):])
	}
}

func (s *storm) settle(what string, ok func() bool) bool {
	s.t.Helper()
	return s.within(2*time.Minute, what, ok)
}

func (s *storm) within(limit time.Duration, what string, ok func() bool) bool {
	s.t.Helper()
	for until := wall.Now().Add(limit); !ok(); {
		if wall.Now().After(until) {
			s.t.Errorf("waited too long: %s", what)
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
	return true
}

func (s *storm) read(sql string, args ...any) string {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var found *string
	if err := s.database.QueryRow(ctx, "SELECT ("+sql+")::text", args...).Scan(&found); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ""
		}
		return "error: " + err.Error()
	}
	if found == nil {
		return ""
	}
	return *found
}

func (s *storm) count(sql string, args ...any) int {
	n, err := strconv.Atoi(s.read(sql, args...))
	if err != nil {
		return -1
	}
	return n
}

func (s *storm) asAdmin(sql string) {
	docker(s.t, "exec", s.postgres, "psql", "-U", "postgres", "-d", "tank", "-v", "ON_ERROR_STOP=1", "-c", sql)
}

func (s *storm) news(host string) story {
	s.lock.Lock()
	defer s.lock.Unlock()
	s.number++
	n := s.number
	token := stormTokens[n%len(stormTokens)]
	made := story{
		number: n, host: host, link: fmt.Sprintf("https://%s/news/%d", host, n),
		title: fmt.Sprintf("%s update story #%d topic T%d", token.name, n, n%(3*len(stormTokens))),
		text: fmt.Sprintf("%s says in story #%d that the fee switch number %d for the %s token is going live. Reference %x.",
			token.name, n, n, token.symbol, s.random.Uint64()),
	}
	s.published[host] = append(s.published[host], made)
	return made
}

func (s *storm) ask(text string) bool {
	s.lock.Lock()
	defer s.lock.Unlock()
	var able []delivery
	for _, d := range s.delivered {
		if n := numberIn(d.text, storyNumber); n >= 0 && !relevant(n) {
			continue
		}
		if d.method == "sendMessage" || d.method == "sendRichMessage" {
			able = append(able, d)
		}
	}
	if len(able) == 0 {
		return false
	}
	recent := able[max(0, len(able)-80):]
	to := recent[s.random.IntN(len(recent))]
	next := asked{update: int64(100 + len(s.questions)), message: int64(900000 + len(s.questions)), to: to.id}
	s.questions = append(s.questions, next)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.updates = append(s.updates, object{"update_id": next.update, "message": object{
		"message_id": next.message, "date": 1, "chat": object{"id": to.chat}, "from": object{"id": 9}, "text": text,
		"reply_to_message": object{"message_id": to.id, "from": object{"id": botID}, "text": "card"},
	}})
	return true
}

func (s *storm) profile() (goroutines, heapMiB, rssMiB, files int) {
	raw, _ := os.ReadFile(filepath.Join(s.folder, "profile"))
	var heap, pid int
	_, _ = fmt.Sscan(string(raw), &goroutines, &heap, &pid)
	status, _ := os.ReadFile(fmt.Sprintf("/proc/%d/statm", pid))
	fields := strings.Fields(string(status))
	if len(fields) > 1 {
		pages, _ := strconv.Atoi(fields[1])
		rssMiB = pages * os.Getpagesize() >> 20
	}
	open, _ := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid))
	return goroutines, heap >> 20, rssMiB, len(open)
}

func (s *storm) containers(all bool) int {
	args := []string{"ps", "-q", "--filter", labels, "--filter", "network=" + s.network}
	if all {
		args = append(args, "-a")
	}
	output, _ := exec.Command("docker", args...).Output()
	return len(strings.Fields(string(output)))
}

func (s *storm) summary() string {
	goroutines, heap, rss, files := s.profile()
	s.lock.Lock()
	defer s.lock.Unlock()
	refused := 0
	for _, n := range s.refusals {
		refused += n
	}
	return fmt.Sprintf("%s starts=%d exits=%v news=%d questions=%d delivered=%d edits=%d hurt=%v refused=%d goroutines=%d heap=%dMiB rss=%dMiB files=%d",
		s.clock.Now().Format("01-02 15:04"), s.starts, s.exits, s.number, len(s.questions), len(s.delivered), s.edits, s.hurt, refused,
		goroutines, heap, rss, files)
}

func (s *storm) tables() string {
	return s.read(`SELECT string_agg(relname || '=' || n, ' ' ORDER BY relname) FROM (
SELECT 'items' AS relname, count(*) AS n FROM items UNION ALL SELECT 'events', count(*) FROM events
UNION ALL SELECT 'sessions', count(*) FROM agent_sessions UNION ALL SELECT 'messages', count(*) FROM agent_messages
UNION ALL SELECT 'analyses', count(*) FROM token_analyses UNION ALL SELECT 'cards', count(*) FROM cards
UNION ALL SELECT 'calls', count(*) FROM calls UNION ALL SELECT 'watches', count(*) FROM watches
UNION ALL SELECT 'telegram', count(*) FROM telegram_messages UNION ALL SELECT 'targets', count(*) FROM capture_targets) x`)
}

func (s *storm) connections() int {
	return s.count(`SELECT count(*) FROM pg_stat_activity WHERE usename = 'tank' AND pid <> pg_backend_pid() AND application_name = ''`)
}

type rule struct{ name, sql string }

var always = []rule{
	{"two open sessions of an event", `SELECT event_id FROM agent_sessions WHERE status = 'OPEN' AND event_id IS NOT NULL GROUP BY 1 HAVING count(*) > 1`},
	{"two open calls of an event and token", `SELECT event_id || ' ' || token_id FROM calls WHERE closed_at IS NULL GROUP BY event_id, token_id HAVING count(*) > 1`},
	{"two results of a call", `SELECT session_id || ' ' || call_id FROM agent_messages WHERE kind = 'TOOL_RESULT' GROUP BY session_id, call_id HAVING count(*) > 1`},
	{"an article twice", `SELECT external_id FROM items WHERE status NOT IN ('EVIDENCE') GROUP BY source_id, external_id HAVING count(*) > 1`},
	{"an item of the analyst without an open session", `SELECT i.item_id FROM items i LEFT JOIN agent_sessions s USING (session_id) WHERE i.status = 'WITH_AGENT' AND s.status IS DISTINCT FROM 'OPEN'`},
	{"an input that waits in a session that is not open", `SELECT m.id::text FROM agent_messages m JOIN agent_sessions s USING (session_id) WHERE m.seq IS NULL AND s.status <> 'OPEN'`},
	{"a running turn in a session that is not open", `SELECT session_id FROM agent_sessions WHERE turn_started_at IS NOT NULL AND status <> 'OPEN'`},
	{"a failed message without a reason", `SELECT id::text FROM telegram_messages WHERE direction = 'OUT' AND status = 'FAILED' AND coalesce(error, '') = ''`},
	{"a card without its message", `SELECT event_id || ':' || version FROM cards c WHERE NOT EXISTS (SELECT 1 FROM telegram_messages m WHERE m.dedup_key = 'card:' || c.event_id || ':' || c.version)`},
	{"a fired watch without its input", `SELECT w.watch_id FROM watches w WHERE w.fired_at IS NOT NULL AND w.status IN ('FIRED') AND w.kind <> 'MILESTONE' AND w.fired_at > (SELECT max(sent_at) - interval '60 days' FROM telegram_messages) AND NOT EXISTS (SELECT 1 FROM agent_messages m WHERE m.dedup_key = 'watch:' || w.watch_id)`},
	{"an expired call without its input", `SELECT call_id FROM calls WHERE closed_by = 'EXPIRED' AND closed_at > (SELECT max(sent_at) - interval '60 days' FROM telegram_messages) AND NOT EXISTS (SELECT 1 FROM agent_messages m WHERE m.dedup_key = 'call-expired:' || calls.call_id)`},
	{"a call opened by a card that was never sent", `SELECT c.call_id FROM calls c WHERE NOT EXISTS (SELECT 1 FROM telegram_messages m WHERE m.dedup_key = 'card:' || c.event_id || ':' || c.card_version AND m.status = 'SENT')`},
	{"two inputs of an item", `SELECT session_id || dedup_key FROM agent_messages WHERE dedup_key IS NOT NULL GROUP BY session_id, dedup_key HAVING count(*) > 1`},
	{"two answers to one question", `SELECT content->>'question' FROM telegram_messages WHERE kind = 'ANSWER' AND content->>'part' = '0' GROUP BY 1 HAVING count(*) > 1`},
	{"a finished item without a result", `SELECT item_id FROM items i WHERE status = 'DONE' AND coalesce(outcome, '') NOT LIKE 'NO_EVENT%' AND NOT EXISTS (SELECT 1 FROM event_items e WHERE e.item_id = i.item_id)`},
}

var atRest = []rule{
	{"an item that is not finished", `SELECT item_id || ' ' || status || ' ' || coalesce(outcome, '') || ' ' || attempts FROM items WHERE status IN ('NEW', 'WITH_AGENT')`},
	{"a turn that never ended", `SELECT session_id || ' ' || turn_attempts || ' ' || turn_started_at FROM agent_sessions WHERE turn_started_at IS NOT NULL OR turn_attempts > 0`},
	{"an input that nobody reads", `SELECT session_id || ' ' || dedup_key FROM agent_messages WHERE seq IS NULL`},
	{"a message that waits", `SELECT id || ' ' || dedup_key || ' ' || coalesce(error, '') FROM telegram_messages WHERE direction = 'OUT' AND status = 'PENDING' AND next_attempt_at < @now`},
	{"a question that waits", `SELECT id || ' ' || coalesce(error, '') FROM telegram_messages WHERE direction = 'IN' AND status = 'NEW'`},
	{"a question without an answer", `SELECT q.id::text FROM telegram_messages q WHERE q.direction = 'IN' AND NOT EXISTS (SELECT 1 FROM telegram_messages a WHERE a.dedup_key LIKE 'answer:' || q.id || ':%')`},
	{"a call of a tool without a result", `SELECT m.session_id || ' ' || (b->'function_tool_call'->>'call_id') FROM agent_messages m, json_array_elements(m.content->'content_blocks') b
WHERE m.kind = 'ASSISTANT' AND b->>'type' = 'function_tool_call' AND NOT EXISTS (SELECT 1 FROM agent_messages r WHERE r.session_id = m.session_id AND r.kind = 'TOOL_RESULT' AND r.call_id = b->'function_tool_call'->>'call_id')`},
}

func (s *storm) broken(rules []rule) (found []string) {
	for _, one := range rules {
		shown := s.read(`SELECT count(*) || ': ' || left(string_agg(x, ', '), 600) FROM (` + strings.ReplaceAll(one.sql, "@now", "'"+s.clock.Now().Add(-time.Minute).Format(time.RFC3339)+"'::timestamptz") + `) AS bad(x)`)
		if shown != "" {
			found = append(found, one.name+" "+shown)
		}
	}
	return found
}

func (s *storm) check(when string) {
	s.t.Helper()
	for _, line := range s.broken(always) {
		s.t.Errorf("%s: %s", when, line)
	}
}

func (s *storm) rest(when string) {
	s.t.Helper()
	s.hurtBy(0)
	var left []string
	ok := func() bool {
		if s.missing() != "" {
			left = []string{"news not stored: " + s.missing()}
			return false
		}
		left = s.broken(atRest)
		return len(left) == 0
	}
	last := wall.Now().Add(6 * time.Minute)
	for !ok() {
		if wall.Now().After(last) {
			for _, line := range left {
				s.t.Errorf("%s, at rest: %s", when, line)
			}
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	s.check(when)
	s.t.Logf("%s: %s", when, s.summary())
	s.lock.Lock()
	failed := maps.Clone(s.refusals)
	s.lock.Unlock()
	for text, n := range failed {
		if !strings.Contains(text, `"VALIDATION"`) {
			s.t.Logf("%s: %d tool calls failed: %s", when, n, text)
		}
	}
	s.t.Logf("%s: %s; items %s; telegram %s; reasons %s; sessions %s", when, s.tables(),
		s.read(`SELECT string_agg(k || '=' || n, ' ' ORDER BY k) FROM (SELECT status || ' ' || coalesce(left(outcome, 18), '') AS k, count(*) AS n FROM items GROUP BY 1) x`),
		s.read(`SELECT string_agg(k || '=' || n, ' ' ORDER BY k) FROM (SELECT kind || ' ' || status AS k, count(*) AS n FROM telegram_messages GROUP BY 1) x`),
		s.read(`SELECT string_agg(k || '=' || n, ' ' ORDER BY k) FROM (SELECT error AS k, count(*) AS n FROM telegram_messages WHERE error IS NOT NULL GROUP BY 1) x`),
		s.read(`SELECT string_agg(k || '=' || n, ' ' ORDER BY k) FROM (SELECT status || ' ' || coalesce(status_reason, '') AS k, count(*) AS n FROM agent_sessions GROUP BY 1) x`))
}

func (s *storm) missing() string {
	s.lock.Lock()
	var links []string
	for _, all := range s.published {
		for _, one := range all {
			links = append(links, one.link)
		}
	}
	s.lock.Unlock()
	return s.read(`SELECT count(*) || ': ' || left(string_agg(link, ', '), 300) FROM unnest($1::text[]) AS link
WHERE NOT EXISTS (SELECT 1 FROM items i WHERE i.external_id = link OR i.url = link) HAVING count(*) > 0`, links)
}

func (s *storm) duplicates() (repeated, unexplained int, examples []string) {
	known := map[int64]bool{}
	rows, err := s.database.Query(context.Background(), `SELECT message_id FROM telegram_messages WHERE direction = 'OUT' AND message_id IS NOT NULL`)
	must(s.t, err)
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	must(s.t, err)
	for _, id := range ids {
		known[id] = true
	}
	s.lock.Lock()
	defer s.lock.Unlock()
	for _, d := range s.delivered {
		if known[d.id] {
			continue
		}
		repeated++
		if !d.ambiguous && d.generation == s.generation {
			unexplained++
			examples = append(examples, d.method+" "+d.text[:min(len(d.text), 200)])
		}
	}
	return repeated, unexplained, examples
}
