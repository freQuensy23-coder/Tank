//go:build integration || docker

package serve_test

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/freQuensy23-coder/Tank/internal/app"
	"github.com/freQuensy23-coder/Tank/internal/captureclient"
	"github.com/freQuensy23-coder/Tank/internal/cli"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	childVariable    = "TANK_E2E_WORLD"
	databaseVariable = "TANK_E2E_MARKET"
	hostHeader       = "X-Stub-Host"
	nameVariable     = "TANK_TEST_DOCKER_NAME"

	alertsChat = int64(-101)
	opsChat    = int64(-102)
	botID      = int64(7)
	patience   = 3 * time.Minute

	company    = "tether.io"
	paper      = "www.coindesk.com"
	fakeKey    = "FAKE-wiring-key"
	codexHost  = "chatgpt.com"
	accessTime = "4102444800"
)

var sandboxName = cmp.Or(os.Getenv(nameVariable), "tankgo-wiring-test")

type object = map[string]any

func TestMain(m *testing.M) {
	if world := os.Getenv(childVariable); world != "" {
		os.Exit(child(world))
	}
	os.Exit(m.Run())
}

type toWorld struct {
	host   string
	direct http.RoundTripper
}

func (r toWorld) RoundTrip(req *http.Request) (*http.Response, error) {
	routed := req.Clone(req.Context())
	routed.Header.Set(hostHeader, req.URL.Host)
	routed.URL.Scheme, routed.URL.Host, routed.Host = "http", r.host, r.host
	resp, err := r.direct.RoundTrip(routed)
	if err == nil {
		resp.Request = req
	}
	return resp, err
}

type anyHost struct{}

func (anyHost) LookupHost(context.Context, string) ([]string, error) {
	return []string{"198.51.100.1"}, nil
}

func child(world string) int {
	transport := toWorld{host: world, direct: &http.Transport{}}
	options := app.Options{
		Environment: config.Environ(), Transport: transport, MarketDatabase: os.Getenv(databaseVariable), SandboxName: sandboxName,
		Capture: captureclient.Deps{Resolver: anyHost{}, Transport: transport},
	}
	for _, change := range childOptions {
		change(&options)
	}
	return cli.Main(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr, options)
}

var childOptions []func(o *app.Options)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type sentMessage struct {
	method string
	chat   int64
	id     int64
	body   string
}

type entry struct{ host, title, link, text, at string }

type world struct {
	t        *testing.T
	address  string
	database *pgxpool.Pool
	settings map[string]string
	folder   string

	front    http.Handler
	mu       sync.Mutex
	entries  []entry
	updates  []object
	sent     []sentMessage
	calls    map[string]int
	problems []string
	traps    []string
	sprung   []string
	hit      chan string
	asked    int

	outputs   string
	replaying bool
	sites     []string
	live      http.HandlerFunc
	web       func(out http.ResponseWriter, req *http.Request, host string) (answered bool)
	patience  time.Duration
}

func newWorld(t *testing.T, databaseURL, marketURL, marketDatabase string) *world {
	t.Helper()
	w := &world{t: t, folder: t.TempDir(), calls: map[string]int{}, hit: make(chan string), sites: []string{company, paper}, patience: patience}
	server := testkit.Server(t, http.HandlerFunc(w.serve))
	target, err := url.Parse(server.URL)
	must(t, err)
	w.address = target.Host
	w.database, err = pgxpool.New(testkit.Context(t), databaseURL)
	must(t, err)
	t.Cleanup(w.database.Close)
	settings := filepath.Join(w.folder, "config")
	must(t, os.CopyFS(settings, os.DirFS(filepath.Join(testkit.RepoRoot(t), "config"))))
	must(t, os.WriteFile(filepath.Join(settings, "sources.yaml"), []byte(`version: test
contact_email: test@example.org
evidence_user_agent: Mozilla/5.0
sources:
- source_id: S21
  name: Tether
  author_organization: Tether
  mode: REST
  interval_s: 1
  feeds:
  - {url: "https://`+company+`/feed/", kind: rss, interval_s: 1}
  priority: CORE
  bucket: STABLECOIN
  source_class: PRIMARY
  cost_class: FREE_OPEN
  auth: NONE
- source_id: S33
  name: CoinDesk
  mode: REST
  interval_s: 1
  feeds:
  - {url: "https://`+paper+`/feed/", kind: rss, interval_s: 1}
  priority: STANDARD
  bucket: MEDIA
  source_class: SECONDARY
  cost_class: FREE_OPEN
  auth: NONE
`), 0o600))
	must(t, os.WriteFile(filepath.Join(settings, "delivery.yaml"), fmt.Appendf(nil,
		"version: test\nalerts_chat_id: %d\nops_chat_id: %d\n", alertsChat, opsChat), 0o600))
	data := filepath.Join(w.folder, "data")
	must(t, os.MkdirAll(filepath.Join(data, "codex"), 0o700))
	auth := filepath.Join(data, "codex", "auth.json")
	token := "FAKE." + base64.RawURLEncoding.EncodeToString([]byte(`{"exp":`+accessTime+`}`)) + ".FAKE_SIGNATURE"
	must(t, os.WriteFile(auth, []byte(`{"auth_mode":"chatgpt","tokens":{"access_token":"`+token+
		`","refresh_token":"FAKE-refresh","account_id":"FAKE-account"},"last_refresh":"`+clock.System{}.Now().UTC().Format(time.RFC3339)+`"}`), 0o600))
	w.settings = map[string]string{
		childVariable: w.address, databaseVariable: marketDatabase, nameVariable: sandboxName,
		"PATH": os.Getenv("PATH"), "HOME": w.folder, "TMPDIR": w.folder,
		"TANK_DATA_DIR": data, "TANK_CONFIG_DIR": settings, "TANK_CODEX_AUTH_PATH": auth,
		"TANK_BUILD_SHA": strings.Repeat("0", 40), "TANK_DATABASE_URL": databaseURL, "TANK_CLICKHOUSE_URL": marketURL,
		"TANK_CODEX_GATEWAY_HOST": "127.0.0.1", "TANK_CODEX_GATEWAY_PORT": "0", "TANK_CODEX_GATEWAY_KEY": fakeKey,
		"TANK_FOUNDRY_API_KEY": fakeKey, "TANK_FIRECRAWL_API_KEY": fakeKey, "TANK_TELEGRAM_TOKEN": "7:FAKE",
		"TANK_OPS_PROGRESS_DELAY_S": "0", "TANK_SANDBOX_IMAGE": "tankgo-wiring-test-none",
		"TANK_SANDBOX_NETWORK": "tankgo-wiring-test-none", "TANK_SANDBOX_MEMORY_MIB": "1024", "TANK_AGENT_DB_PASSWORD": fakeKey,
	}
	return w
}

func (w *world) problem(format string, args ...any) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.problems = append(w.problems, fmt.Sprintf(format, args...))
}

func (w *world) sound() {
	w.t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.problems) > 0 {
		w.t.Fatal(strings.Join(w.problems, "\n"))
	}
}

func (w *world) called(name string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.calls[name]
}

func (w *world) arm(names ...string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.traps = append(w.traps, names...)
}

func (w *world) armed(name string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	at := slices.Index(w.traps, name)
	if at < 0 {
		return false
	}
	w.traps = slices.Delete(w.traps, at, at+1)
	w.sprung = append(w.sprung, name)
	return true
}

func (w *world) step(ctx context.Context, name string) {
	if !w.armed(name) {
		return
	}
	w.hit <- name
	<-ctx.Done()
	panic(http.ErrAbortHandler)
}

func (w *world) later(name string, after time.Duration) {
	if w.armed(name) {
		go func() {
			_ = clock.System{}.Sleep(context.Background(), after)
			w.hit <- name
		}()
	}
}

func (w *world) serve(out http.ResponseWriter, req *http.Request) {
	host := req.Header.Get(hostHeader)
	raw, _ := io.ReadAll(req.Body)
	req.Body = io.NopCloser(bytes.NewReader(raw))
	w.mu.Lock()
	w.calls[host]++
	w.mu.Unlock()
	if w.front != nil {
		w.front.ServeHTTP(out, req)
		return
	}
	switch {
	case w.web != nil && w.web(out, req, host):
	case host == "api.telegram.org":
		w.telegram(out, req)
	case host == codexHost && w.live != nil:
		w.live(out, req)
	case host == codexHost:
		w.model(out, req)
	case strings.HasSuffix(host, ".services.ai.azure.com"):
		w.classify(out, req)
	case strings.Contains(host, "firecrawl"):
		w.search(out, req)
	case slices.Contains(w.sites, host):
		w.site(out, req, host)
	case strings.HasPrefix(req.URL.Path, "/streams"):
		_, _ = fmt.Fprintf(out, `{"now":%q,"streams":[]}`, clock.System{}.Now().UTC().Format(time.RFC3339))
	case strings.HasPrefix(req.URL.Path, "/repair"):
		_, _ = io.WriteString(out, `{"instruments":{}}`)
	default:
		http.NotFound(out, req)
	}
}

func (w *world) search(out http.ResponseWriter, req *http.Request) {
	w.step(req.Context(), "firecrawl")
	out.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(out, `{"success":true,"data":{"web":[{"url":"https://tether.io/news/fee","title":"Fee switch",`+
		`"description":"Uniswap launches a fee switch."}]},"creditsUsed":2}`)
}

func (w *world) site(out http.ResponseWriter, req *http.Request, host string) {
	w.mu.Lock()
	entries := slices.DeleteFunc(slices.Clone(w.entries), func(e entry) bool { return e.host != host })
	w.mu.Unlock()
	if !slices.Contains([]string{"/feed/", "/latest.rss"}, req.URL.Path) {
		for _, e := range entries {
			if strings.HasSuffix(e.link, req.URL.Path) {
				out.Header().Set("Content-Type", "text/html")
				_, _ = fmt.Fprintf(out, "<html><head><title>%s</title></head><body><article><p>%s</p></article></body></html>", e.title, e.text)
				return
			}
		}
		http.NotFound(out, req)
		return
	}
	if len(entries) > 0 {
		w.step(req.Context(), "feed:"+host)
	}
	out.Header().Set("Content-Type", "application/rss+xml")
	_, _ = io.WriteString(out, `<?xml version="1.0"?><rss version="2.0"><channel><title>News</title>`)
	for _, e := range slices.Backward(entries) {
		_, _ = fmt.Fprintf(out, "<item><title>%s</title><link>%s</link><guid>%s</guid>%s<description>%s</description></item>",
			e.title, e.link, e.link, e.at, e.text)
	}
	_, _ = io.WriteString(out, "</channel></rss>")
}

func (w *world) publish(host, title, text string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.entries = append(w.entries, entry{host: host, title: title, link: "https://" + host + "/news/fee", text: text})
}

func (w *world) classify(out http.ResponseWriter, req *http.Request) {
	var asked struct {
		Questions map[string]any `json:"questions"`
	}
	if err := json.NewDecoder(req.Body).Decode(&asked); err != nil || len(asked.Questions) != 1 {
		w.problem("Decision-1 was asked %d questions: %v", len(asked.Questions), err)
	}
	for name := range asked.Questions {
		w.step(req.Context(), "classify:"+name)
		w.mu.Lock()
		w.calls["classify:"+name]++
		w.mu.Unlock()
		_, _ = fmt.Fprintf(out, `{"model":"microsoft-decision-1","answers":{%q:{"type":"noul","noul":0.97}},`+
			`"usage":{"input_tokens":10,"output_tokens":1}}`, name)
	}
}

func (w *world) telegram(out http.ResponseWriter, req *http.Request) {
	method := path.Base(req.URL.Path)
	raw, _ := io.ReadAll(req.Body)
	body := object{}
	_ = json.Unmarshal(raw, &body)
	w.mu.Lock()
	w.calls[method]++
	w.mu.Unlock()
	chat, _ := body["chat_id"].(float64)
	result := "true"
	switch {
	case method == "getUpdates":
		offset, _ := body["offset"].(float64)
		result = w.nextUpdates(req.Context(), int64(offset))
	case method == "getMe":
		result = fmt.Sprintf(`{"id":%d}`, botID)
	case strings.HasPrefix(method, "send") && method != "sendChatAction":
		w.mu.Lock()
		id := 5000 + int64(len(w.sent))
		w.sent = append(w.sent, sentMessage{method: method, chat: int64(chat), id: id, body: string(raw)})
		w.mu.Unlock()
		if int64(chat) == alertsChat {
			w.step(req.Context(), "send:"+w.sending(string(raw)))
		}
		result = fmt.Sprintf(`{"message_id":%d,"date":1}`, id)
	}
	_, _ = io.WriteString(out, `{"ok":true,"result":`+result+`}`)
}

func (w *world) sending(body string) string {
	if strings.Contains(body, finalAnswer) {
		return "answer"
	}
	if strings.Contains(body, researchVerdict) {
		return "report"
	}
	return "card"
}

func (w *world) nextUpdates(ctx context.Context, offset int64) string {
	for deadline := (clock.System{}).Mono() + time.Second; ctx.Err() == nil && (clock.System{}).Mono() < deadline; {
		var due []object
		past := false
		w.mu.Lock()
		for _, update := range w.updates {
			if update["update_id"].(int64) >= offset {
				due = append(due, update)
			} else {
				past = true
			}
		}
		w.mu.Unlock()
		if past {
			w.step(ctx, "question stored")
		}
		if len(due) > 0 {
			w.step(ctx, "question shown")
			raw, _ := json.Marshal(due)
			return string(raw)
		}
		_ = clock.System{}.Sleep(ctx, 20*time.Millisecond)
	}
	return "[]"
}

func (w *world) reply(to int64, text string) { w.replyIn(alertsChat, to, text) }

func (w *world) replyIn(chat, to int64, text string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	id := int64(100 + len(w.updates))
	w.updates = append(w.updates, object{"update_id": id, "message": object{
		"message_id": 9000 + id, "date": 1, "chat": object{"id": chat}, "from": object{"id": 9}, "text": text,
		"reply_to_message": object{"message_id": to, "from": object{"id": botID}, "text": "card"},
	}})
}

func (w *world) messages(chat int64) []sentMessage {
	w.mu.Lock()
	defer w.mu.Unlock()
	var found []sentMessage
	for _, m := range w.sent {
		if m.chat == chat {
			found = append(found, m)
		}
	}
	return found
}

func (w *world) text(sql string, args ...any) string {
	w.t.Helper()
	var found *string
	if err := w.database.QueryRow(context.Background(), "SELECT ("+sql+")::text", args...).Scan(&found); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
	if found == nil {
		return ""
	}
	return *found
}

func (w *world) is(want, sql string, args ...any) {
	w.t.Helper()
	if got := w.text(sql, args...); got != want {
		w.t.Errorf("%s: got %q, want %q", sql, got, want)
	}
}

func (w *world) until(what string, ok func() bool) {
	w.t.Helper()
	var system clock.System
	deadline := system.Mono() + w.patience
	for !ok() {
		w.sound()
		if system.Mono() > deadline {
			w.t.Fatalf("waited too long: %s", what)
		}
		_ = system.Sleep(testkit.Context(w.t), 50*time.Millisecond)
	}
}

func (w *world) command(args ...string) *exec.Cmd {
	made := exec.Command(os.Args[0], args...)
	made.Dir = w.folder
	for name, value := range w.settings {
		made.Env = append(made.Env, name+"="+value)
	}
	return made
}

type process struct {
	w      *world
	run    *exec.Cmd
	log    string
	from   int64
	done   chan struct{}
	failed error
}

func (w *world) start(args ...string) *process {
	w.t.Helper()
	p := &process{w: w, run: w.command(append([]string{"serve"}, args...)...), done: make(chan struct{})}
	p.log = filepath.Join(w.folder, "serve.log")
	log, err := os.OpenFile(p.log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	must(w.t, err)
	before, err := log.Stat()
	must(w.t, err)
	p.from = before.Size()
	p.run.Stdout, p.run.Stderr = log, log
	must(w.t, p.run.Start())
	go func() {
		p.failed = p.run.Wait()
		_ = log.Close()
		close(p.done)
	}()
	w.t.Cleanup(func() {
		p.kill()
		if w.t.Failed() {
			text, _ := os.ReadFile(p.log)
			for line := range strings.Lines(string(text)) {
				if !strings.Contains(line, "source feed read") || !strings.Contains(line, "items=0") {
					w.t.Log(strings.TrimSpace(line))
				}
			}
			w.t.Log(w.text(`SELECT string_agg(concat_ws(' ', seq, kind, tool, tool_status, left(content::text, 700)), E'\n' ORDER BY id) FROM agent_messages`))
		}
	})
	return p
}

func (p *process) ended() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

func (p *process) kill() {
	_ = p.run.Process.Kill()
	<-p.done
}

func (p *process) starting() bool {
	text, err := os.ReadFile(p.log)
	must(p.w.t, err)
	return strings.Contains(string(text[p.from:]), "Tank is starting")
}

func (p *process) stop() {
	p.w.t.Helper()
	p.w.until("the service has begun", func() bool { return p.starting() || p.ended() })
	must(p.w.t, p.run.Process.Signal(syscall.SIGTERM))
	select {
	case <-p.done:
	case <-time.After(patience):
		p.w.t.Fatal("the service did not stop")
	}
	if p.failed != nil {
		p.w.t.Errorf("the service stopped with %v", p.failed)
	}
}

func (w *world) running() bool {
	return w.text(`SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND granted
AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`) != "0"
}

func (w *world) output(args ...string) (stdout string, code int) {
	w.t.Helper()
	made := w.command(args...)
	var failed strings.Builder
	made.Stderr = &failed
	raw, _ := made.Output()
	return string(raw) + failed.String(), made.ProcessState.ExitCode()
}
