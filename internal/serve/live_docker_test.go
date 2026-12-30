//go:build docker && live

package serve_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	marketclient "github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/replay"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/capturedb"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	liveKey         = "LOCAL_CODEX_API_KEY"
	liveURL         = "http://127.0.0.1:18899/v1/responses"
	liveCases       = "TANK_LIVE_CASES"
	liveTranscripts = "TANK_LIVE_TRANSCRIPTS"
	livePatience    = 60 * time.Minute
	liveAge         = 3 * time.Minute
)

type tale struct {
	file, source, host, title, body, second, link, text string
}

var (
	proposal = tale{
		file: "aave-tempo.json", source: "S23", host: "governance.aave.com",
		second: "Aave community backs plan to deploy V4 lending protocol on Stripe-backed Tempo", link: "/business/aave-v4-tempo-deployment",
		text: "Aave governance participants have voiced support for a proposal to deploy Aave Protocol V4 on Tempo, the payments " +
			"blockchain incubated by Stripe and Paradigm. The proposal, posted on the Aave governance forum as an ARFC, would bring lending " +
			"markets for stablecoins to the network. A Snapshot vote is expected to follow the forum discussion, and an onchain AIP vote would " +
			"be needed before any deployment. The ARFC stage does not commit the DAO to a launch date, a delegate wrote in the thread.",
	}
	launch = tale{
		file: "uniswap-exit.json", source: "S15", host: "blog.uniswap.org",
		second: "Uniswap's new hook lets liquidity providers charge different fees for buying and selling", link: "/tech/uniswap-volatilepair-hook",
		text: "Uniswap has launched VolatilePair Hook on Ethereum mainnet, a Uniswap v4 dynamic-fee hook that starts with the ETH/USDC pair. " +
			"The hook sets separate fees for buying and selling and recalculates them on every swap, so that liquidity providers keep more of " +
			"the value lost to arbitrage. Uniswap Labs said more pairs may follow. The company did not announce any change to the UNI token " +
			"or to the protocol fee.",
	}
	fees = tale{
		file: "uniswap-exit.json", source: "S15", host: "blog.uniswap.org",
		title: "Fees Are On: Uniswap Protocol Fees Now Burn UNI on Ethereum Mainnet",
		body: "Uniswap governance has passed the onchain vote that turns on protocol fees, and the change is live on Ethereum mainnet as of today. " +
			"From this block, one sixth of the swap fees paid in v2 pools and in the largest v3 pools goes to a contract instead of liquidity " +
			"providers. Anyone can claim the collected tokens only by burning UNI, so protocol usage now removes UNI from supply. " +
			"The vote also approved a one-time burn of 100 million UNI from the governance treasury, executed today in the same transaction. " +
			"The final tally was 125,342,017 UNI in favor and 742 against. The pools with fees turned on account for about 80 to 95 percent of " +
			"liquidity provider fees on Ethereum mainnet. Unichain sequencer fees, after Optimism's share and L1 data costs, flow into the same " +
			"burn mechanism. Fees on L2s and in v4 need a separate vote; the first proposal is expected in the coming weeks. " +
			"Uniswap Labs has set its interface, wallet and API fees to zero.",
		second: "Uniswap burns 100 million UNI as long-awaited protocol fee switch goes live", link: "/tech/uniswap-fee-switch-burn",
		text: "Decentralized exchange Uniswap has switched on protocol fees on Ethereum mainnet after a nearly unanimous governance vote, and " +
			"100 million UNI were burned from the treasury in the same transaction. Fees from v2 and selected v3 pools will be used to burn " +
			"more UNI. Uniswap Labs has set its own interface fees to zero, according to the company's blog.",
	}
)

var stamp = regexp.MustCompile(`"(20\d\d-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?)(?:Z|\+00:00)"`)

type fault struct {
	name  string
	apply func(out http.ResponseWriter, req *http.Request) (handled bool)
}

type live struct {
	w      *world
	tale   tale
	folder string
	number int
	faults []fault
	cut    func(body object) object
	seen   []object
	client http.Client
}

func newLiveWorld(t *testing.T, name string, told tale) (*world, *live) {
	t.Helper()
	if os.Getenv(liveKey) == "" || os.Getenv(liveCases) == "" || os.Getenv(liveTranscripts) == "" {
		t.Fatalf("%s, %s and %s are needed", liveKey, liveCases, liveTranscripts)
	}
	w := newDockerWorld(t)
	l := &live{w: w, tale: told, folder: filepath.Join(os.Getenv(liveTranscripts), name)}
	must(t, os.RemoveAll(l.folder))
	must(t, os.MkdirAll(l.folder, 0o700))
	w.live, w.sites, w.patience = l.serve, []string{told.host, paper}, livePatience
	settings := w.settings["TANK_CONFIG_DIR"]
	must(t, os.WriteFile(filepath.Join(settings, "sources.yaml"), []byte(`version: test
contact_email: test@example.org
evidence_user_agent: Mozilla/5.0
sources:
- source_id: `+told.source+`
  name: `+told.host+`
  mode: REST
  interval_s: 5
  feeds:
  - {url: "https://`+told.host+`/latest.rss", kind: rss, interval_s: 5}
  priority: CORE
  bucket: PROTOCOL_ISSUER
  source_class: PRIMARY
  cost_class: FREE_OPEN
  auth: NONE
- source_id: S33
  name: CoinDesk
  mode: REST
  interval_s: 5
  feeds:
  - {url: "https://`+paper+`/feed/", kind: rss, interval_s: 5}
  priority: SECONDARY
  bucket: NEWS_RSS
  source_class: SECONDARY
  cost_class: FREE_OPEN
  auth: NONE
`), 0o600))
	t.Cleanup(func() { l.dump(t) })
	return w, l
}

func (l *live) fail(faults ...fault) {
	l.w.mu.Lock()
	defer l.w.mu.Unlock()
	l.faults = append(l.faults, faults...)
}

func answerWith(name string, status int, header map[string]string, body string) fault {
	return fault{name: name, apply: func(out http.ResponseWriter, _ *http.Request) bool {
		for key, value := range header {
			out.Header().Set(key, value)
		}
		out.WriteHeader(status)
		_, _ = io.WriteString(out, body)
		return true
	}}
}

func (l *live) serve(out http.ResponseWriter, req *http.Request) {
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		return
	}
	var asked object
	if err := json.Unmarshal(raw, &asked); err != nil {
		l.w.problem("the model request is not readable: %v", err)
	}
	l.w.mu.Lock()
	l.number++
	number := l.number
	l.seen = append(l.seen, asked)
	var next *fault
	if len(l.faults) > 0 {
		next, l.faults = &l.faults[0], l.faults[1:]
	}
	cut := l.cut
	l.w.mu.Unlock()
	l.save(fmt.Sprintf("%03d-request.json", number), raw)
	if next != nil && next.apply != nil {
		l.save(fmt.Sprintf("%03d-fault.txt", number), []byte(next.name))
		if next.apply(out, req) {
			return
		}
	}
	forwarded, err := http.NewRequestWithContext(req.Context(), http.MethodPost, liveURL, bytes.NewReader(raw))
	if err != nil {
		l.w.problem("%v", err)
		return
	}
	forwarded.Header.Set("Content-Type", "application/json")
	forwarded.Header.Set("Accept", "text/event-stream")
	forwarded.Header.Set("Authorization", "Bearer "+os.Getenv(liveKey))
	l.w.step(req.Context(), fmt.Sprintf("model:%d", number))
	l.w.later(fmt.Sprintf("inside:%d", number), time.Second)
	answer, err := l.client.Do(forwarded)
	if err != nil {
		if req.Context().Err() == nil {
			l.w.problem("the live model: %v", err)
		}
		return
	}
	defer func() { _ = answer.Body.Close() }()
	body, err := io.ReadAll(answer.Body)
	if err != nil {
		l.save(fmt.Sprintf("%03d-broken.txt", number), []byte(err.Error()))
		return
	}
	final := lastResponse(body)
	if cut != nil && final != nil {
		if changed := cut(final); changed != nil {
			encoded, _ := json.Marshal(object{"type": "response." + changed["status"].(string), "response": changed})
			body = fmt.Appendf(nil, "event: response.%s\ndata: %s\n\n", changed["status"], encoded)
			final = changed
		}
	}
	if final == nil {
		l.save(fmt.Sprintf("%03d-response-%d.txt", number, answer.StatusCode), body)
	} else {
		shown, _ := json.MarshalIndent(final, "", " ")
		l.save(fmt.Sprintf("%03d-response.json", number), shown)
		for _, one := range list(final["output"]) {
			if one["type"] == "function_call" {
				l.w.later(fmt.Sprintf("tool:%v", one["name"]), map[bool]time.Duration{true: 6 * time.Second, false: 100 * time.Millisecond}[one["name"] == "bash"])
			}
		}
	}
	out.Header().Set("Content-Type", answer.Header.Get("Content-Type"))
	out.WriteHeader(answer.StatusCode)
	_, _ = out.Write(body)
}

func list(value any) []object {
	var found []object
	values, _ := value.([]any)
	for _, one := range values {
		if made, ok := one.(object); ok {
			found = append(found, made)
		}
	}
	return found
}

func lastResponse(body []byte) object {
	var found object
	lines := bufio.NewScanner(bytes.NewReader(body))
	lines.Buffer(nil, 64<<20)
	var items []any
	for lines.Scan() {
		data, is := strings.CutPrefix(lines.Text(), "data: ")
		if !is {
			continue
		}
		var event object
		if json.Unmarshal([]byte(data), &event) != nil {
			continue
		}
		if event["type"] == "response.output_item.done" {
			items = append(items, event["item"])
		}
		if response, ok := event["response"].(object); ok && slices.Contains(
			[]any{"response.completed", "response.incomplete", "response.failed"}, event["type"]) {
			found = response
		}
	}
	if found != nil && len(list(found["output"])) == 0 {
		found["output"] = items
	}
	return found
}

func (l *live) save(name string, content []byte) {
	if err := os.WriteFile(filepath.Join(l.folder, name), content, 0o600); err != nil {
		l.w.problem("%v", err)
	}
}

func (l *live) dump(t *testing.T) {
	for name, sql := range map[string]string{
		"messages": `SELECT json_agg(m ORDER BY m.id) FROM agent_messages m`,
		"sessions": `SELECT json_agg(s) FROM agent_sessions s`,
		"events": `SELECT json_agg(e) FROM (SELECT event_id, statement, token_ids, entities, lifecycle, merged_into, known_at, last_news_at
FROM events) e`,
		"analyses": `SELECT json_agg(a ORDER BY a.created_at) FROM (SELECT analysis_id, event_id, token_id, cutoff, created_at, move_class,
data_confidence, truth, build FROM token_analyses) a`,
		"decisions":  `SELECT json_agg(d ORDER BY d.created_at) FROM decisions d`,
		"milestones": `SELECT json_agg(m ORDER BY m.due_at) FROM milestones m`,
		"telegram": `SELECT json_agg(m ORDER BY m.id) FROM (SELECT id, direction, kind, dedup_key, chat_id, message_id, reply_to, event_id,
decision_id, item_id, session_id, content, status, attempts, error, created_at, sent_at FROM telegram_messages) m`,
		"items": `SELECT json_agg(to_jsonb(i) - 'search') FROM items i`,
	} {
		var found *string
		if err := l.w.database.QueryRow(context.Background(), "SELECT ("+sql+")::text").Scan(&found); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if found != nil {
			var shown bytes.Buffer
			_ = json.Indent(&shown, []byte(*found), "", " ")
			l.save("db-"+name+".json", shown.Bytes())
		}
	}
	if text, err := os.ReadFile(filepath.Join(l.w.folder, "serve.log")); err == nil {
		l.save("serve.log", text)
	}
	sent, _ := json.MarshalIndent(func() (shown []object) {
		for _, m := range l.w.sent {
			shown = append(shown, object{"method": m.method, "chat": m.chat, "id": m.id, "body": m.body})
		}
		return shown
	}(), "", " ")
	l.save("sent.json", sent)
}

func (l *live) market() (first, second entry) {
	t := l.w.t
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(os.Getenv(liveCases), l.tale.file))
	must(t, err)
	var head struct {
		Items []struct {
			URL   string `json:"url"`
			Title string `json:"title"`
			Body  string `json:"body"`

			KnownAt time.Time `json:"known_at"`
		} `json:"items"`
	}
	must(t, json.Unmarshal(raw, &head))
	item := head.Items[0]
	published := clock.System{}.Now().Add(-liveAge).Truncate(time.Minute)
	move := published.Sub(item.KnownAt.Truncate(time.Minute))
	raw = stamp.ReplaceAllFunc(raw, func(found []byte) []byte {
		at, err := time.Parse("2006-01-02T15:04:05.999999999", string(stamp.FindSubmatch(found)[1]))
		if err != nil {
			return found
		}
		return []byte(`"` + at.Add(move).Format("2006-01-02T15:04:05.000000") + `Z"`)
	})
	loaded, err := replay.Load(raw)
	must(t, err)
	rows := loaded.VisibleMarket(loaded.Cutoff())
	lines := map[string][][]byte{}
	for i, row := range rows {
		table := row.Row.Table()
		lines[table] = append(lines[table], row.Row.JSON(row.RecordedAt(loaded), uint64(i+1)))
	}
	client, err := marketclient.New(l.w.settings["TANK_CLICKHOUSE_URL"], nil, nil, "")
	must(t, err)
	for table, made := range lines {
		for part := range slices.Chunk(made, 50000) {
			must(t, client.Insert(testkit.Context(t), "mkt."+table, part))
		}
		t.Logf("%d rows of %s", len(made), table)
	}
	database, err := store.Open(testkit.Context(t), store.Config{URL: l.w.settings["TANK_DATABASE_URL"]})
	must(t, err)
	defer database.Close()
	must(t, database.InTx(testkit.Context(t), func(ctx context.Context, tx store.Tx) error {
		for _, row := range loaded.VisibleSupply(loaded.Cutoff()) {
			if err := capturedb.AddSupply(ctx, tx, row.Row); err != nil {
				return err
			}
		}
		return nil
	}))
	day := " " + published.Format("January 2, 2006") + " "
	if l.tale.title != "" {
		item.Title, item.Body, item.URL = l.tale.title, l.tale.body, "https://"+l.tale.host+"/fees-are-on"
	}
	body := strings.ReplaceAll(item.Body, " "+item.KnownAt.Format("January 2, 2006")+" ", day)
	first = entry{
		host: l.tale.host, title: html.EscapeString(item.Title), link: item.URL, text: html.EscapeString(body),
		at: "<pubDate>" + published.Format(time.RFC1123Z) + "</pubDate>",
	}
	second = entry{
		host: paper, title: html.EscapeString(l.tale.second), link: "https://" + paper + l.tale.link, text: html.EscapeString(l.tale.text),
		at: "<pubDate>" + published.Add(liveAge).Format(time.RFC1123Z) + "</pubDate>",
	}
	return first, second
}

func (w *world) add(e entry) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.entries = append(w.entries, e)
}

func (s *service) idle(what string, turns int) {
	s.w.t.Helper()
	s.until(what, func() bool {
		return s.w.text(`SELECT count(*) >= $1 AND count(*) FILTER (WHERE m.seq IS NULL) = 0
 AND NOT EXISTS (SELECT 1 FROM agent_sessions WHERE status = 'OPEN' AND turn_started_at IS NOT NULL)
 FROM agent_messages m WHERE kind = 'INPUT'`, turns) == "true"
	})
}

func (w *world) begin() *service {
	s := &service{w: w, process: w.start()}
	s.until("the first read of the feeds", func() bool {
		return w.text(`SELECT count(*) FROM feeds WHERE last_ok_at IS NOT NULL`) == "2"
	})
	return s
}

func (w *world) whole() {
	w.t.Helper()
	w.is("0", `SELECT count(*) FROM (SELECT 1 FROM agent_messages WHERE kind = 'TOOL_RESULT' GROUP BY session_id, call_id HAVING count(*) > 1) twice`)
	w.is("0", `SELECT count(*) FROM agent_messages a, json_array_elements(a.content->'content_blocks') b WHERE a.kind = 'ASSISTANT'
AND b->>'type' = 'function_tool_call' AND NOT EXISTS (SELECT 1 FROM agent_messages r WHERE r.kind = 'TOOL_RESULT'
  AND r.session_id = a.session_id AND r.call_id = b->'function_tool_call'->>'call_id')
AND NOT EXISTS (SELECT 1 FROM agent_sessions s WHERE s.session_id = a.session_id AND s.turn_started_at IS NOT NULL
  AND a.seq = (SELECT max(seq) FROM agent_messages l WHERE l.session_id = s.session_id AND l.kind = 'ASSISTANT'))`)
	w.is("0", `SELECT count(*) FROM agent_sessions WHERE status = 'FAILED'`)
	w.sound()
}

const analysisQuestion = "Проверь скриптом на Python в песочнице: сколько минутных свечей UNI есть в ClickHouse за последние 24 часа по каждой бирже, " +
	"какая биржа дала самый большой оборот в USD, и для неё найди час с наибольшим оборотом. " +
	"Затем вторым запросом посчитай изменение цены внутри этого часа и сравни со временем публикации нашей новости из PostgreSQL. Ответь коротко, с числами."

func (l *live) ask(text string) {
	l.w.t.Helper()
	card := l.w.text(`SELECT message_id FROM telegram_messages WHERE kind = 'ITEM' AND message_id IS NOT NULL ORDER BY id LIMIT 1`)
	var id int64
	if _, err := fmt.Sscan(card, &id); err != nil {
		l.w.t.Fatalf("no Ops card to reply to: %v", err)
	}
	l.w.replyIn(opsChat, id, text)
}

func (s *service) answered(count int) string {
	s.w.t.Helper()
	s.until(fmt.Sprintf("answer %d", count), func() bool {
		return s.w.text(`SELECT count(*) FROM telegram_messages WHERE dedup_key LIKE 'answer:%:0' AND status = 'SENT'`) == fmt.Sprint(count)
	})
	return s.w.text(`SELECT content FROM telegram_messages WHERE dedup_key LIKE 'answer:%:0' ORDER BY id DESC LIMIT 1`)
}

func (s *service) follows(e entry) {
	s.w.t.Helper()
	s.w.add(e)
	s.until("the second item", func() bool {
		return s.w.text(`SELECT count(*) FROM items WHERE source_id = 'S33' AND status NOT IN ('NEW', 'WITH_AGENT', 'EVIDENCE')`) == "1"
	})
	s.idle("the second item", 2)
}

func (l *live) extended() {
	t := l.w.t
	t.Helper()
	l.w.mu.Lock()
	seen := slices.Clone(l.seen)
	l.w.mu.Unlock()
	last, reasoning, compared := map[string][]object{}, 0, 0
	for i, asked := range seen {
		key, _ := asked["prompt_cache_key"].(string)
		if strings.HasSuffix(key, ":compaction") {
			delete(last, strings.TrimSuffix(key, ":compaction"))
			continue
		}
		input := list(asked["input"])
		for _, one := range input {
			if one["type"] == "reasoning" {
				reasoning++
			}
		}
		before := last[key]
		last[key] = input
		if len(before) == 0 {
			continue
		}
		compared++
		for n, one := range before {
			if n >= len(input) || !same(one, input[n]) {
				t.Errorf("request %d changed part %d of the conversation:\n%s", i+1, n, brief(one))
				break
			}
		}
	}
	t.Logf("%d requests extend the one before them, with %d reasoning items sent back", compared, reasoning)
}

func silent(item object) bool {
	return item["type"] == "reasoning" || item["type"] == "message" &&
		!slices.ContainsFunc(list(item["content"]), func(part object) bool { return part["text"] != "" })
}

func (l *live) kept() {
	t := l.w.t
	t.Helper()
	files, err := filepath.Glob(filepath.Join(l.folder, "*-response.json"))
	must(t, err)
	l.w.mu.Lock()
	seen := slices.Clone(l.seen)
	l.w.mu.Unlock()
	for _, file := range files {
		var number int
		_, _ = fmt.Sscanf(filepath.Base(file), "%d-", &number)
		raw, err := os.ReadFile(file)
		must(t, err)
		var answer object
		must(t, json.Unmarshal(raw, &answer))
		spoken := slices.ContainsFunc(list(answer["output"]), func(item object) bool { return !silent(item) })
		if number >= len(seen) || !spoken || strings.HasSuffix(fmt.Sprint(seen[number-1]["prompt_cache_key"]), ":compaction") ||
			seen[number]["prompt_cache_key"] != seen[number-1]["prompt_cache_key"] {
			continue
		}
		next := list(seen[number]["input"])
		if len(next) <= len(list(seen[number-1]["input"])) {
			continue
		}
		next = next[len(list(seen[number-1]["input"])):]
		for n, one := range list(answer["output"]) {
			if n >= len(next) {
				t.Errorf("response %d: item %d is not in the next request", number, n)
				break
			}
			for _, name := range []string{"id", "phase", "encrypted_content", "call_id", "name", "arguments"} {
				if one[name] != nil && next[n][name] != one[name] {
					t.Errorf("response %d item %d: %s was %.200v, sent back %.200v", number, n, name, one[name], next[n][name])
				}
			}
		}
	}
}

func same(a, b object) bool {
	first, _ := json.Marshal(a)
	second, _ := json.Marshal(b)
	return bytes.Equal(first, second)
}

func brief(one object) string {
	raw, _ := json.Marshal(one)
	return string(raw[:min(len(raw), 500)])
}

func (w *world) first(told *live) (*service, entry) {
	first, second := told.market()
	s := w.begin()
	w.add(first)
	return s, second
}

func TestLiveNewsBecomesAnAlertAndAnAnswer(t *testing.T) {
	w, l := newLiveWorld(t, "fees", fees)
	s, second := w.first(l)
	s.idle("the first analysis", 1)
	alerts := w.messages(alertsChat)
	t.Logf("%d alerts after the first item, %d model requests", len(alerts), l.number)
	s.follows(second)
	w.is("1", `SELECT count(*) FROM agent_sessions`)
	if len(alerts) == 0 {
		s.process.stop()
		t.Fatal("no alert was sent")
	}
	w.reply(alerts[0].id, analysisQuestion)
	t.Logf("answer: %s", s.answered(1))
	s.process.stop()
	w.whole()
	l.extended()
	l.kept()
}

func TestLiveNewsWithoutAnAlert(t *testing.T) {
	for name, told := range map[string]tale{"proposal": proposal, "launch": launch} {
		t.Run(name, func(t *testing.T) {
			w, l := newLiveWorld(t, name, told)
			s, second := w.first(l)
			s.idle("the first analysis", 1)
			s.follows(second)
			w.is("1", `SELECT count(*) FROM agent_sessions`)
			l.ask(analysisQuestion)
			t.Logf("answer: %s", s.answered(1))
			s.process.stop()
			w.whole()
			l.extended()
			l.kept()
		})
	}
}

const slowQuestion = "Запусти в песочнице одной командой bash: echo started >> /workspace/marks.txt; sleep 25; echo finished >> /workspace/marks.txt. " +
	"Затем отдельной командой покажи /workspace/marks.txt и ответь, что в файле и прерывалась ли команда."

func TestLiveKillsInsideCallsAndTools(t *testing.T) {
	w, l := newLiveWorld(t, "kills", launch)
	w.arm("inside:1", "model:3", "inside:5", "tool:decide")
	s, _ := w.first(l)
	s.idle("the analysis", 1)
	kills := s.kills
	w.arm("tool:bash")
	l.ask(slowQuestion)
	text := s.answered(1)
	t.Logf("%d and %d kills %v, answer: %s", kills, s.kills-kills, w.sprung, text)
	s.process.stop()
	w.whole()
	l.extended()
	w.is("1", `SELECT count(*) FROM events`)
	w.is("1", `SELECT count(*) FROM items JOIN events USING (event_id)`)
	w.is("1", `SELECT count(*) FROM decisions`)
	if s.kills == kills || !strings.Contains(w.text(`SELECT string_agg(content->>'text', ' ') FROM agent_messages WHERE tool = 'bash'`), interrupted) {
		t.Error("no command was interrupted")
	}
}

func TestLiveStopInsideAToolAndGoOn(t *testing.T) {
	w, l := newLiveWorld(t, "stop", launch)
	w.settings["TANK_SHUTDOWN_GRACE_S"] = "2"
	s, _ := w.first(l)
	s.idle("the analysis", 1)
	l.ask(slowQuestion)
	s.until("the command", func() bool {
		return w.text(`SELECT kind = 'ASSISTANT' AND content::text LIKE '%sleep 25%' FROM agent_messages ORDER BY id DESC LIMIT 1`) == "true"
	})
	_ = clock.System{}.Sleep(testkit.Context(t), 3*time.Second)
	began := clock.System{}.Mono()
	s.process.stop()
	t.Logf("stopped after %s", clock.System{}.Mono()-began)
	w.is("true", `SELECT turn_started_at IS NOT NULL AND turn_attempts = 0 FROM agent_sessions`)
	s.process = w.start()
	t.Logf("answer: %s", s.answered(1))
	s.process.stop()
	w.whole()
	l.extended()
}

func streamed(kind, rest string) string {
	return "event: response." + kind + "\ndata: " + `{"type":"response.` + kind + `","response":{"id":"resp_fault","object":"response",` +
		`"model":"gpt-6.1-sol","status":"` + kind + `","output":[]` + rest + "}}\n\n"
}

const cutCall = `{"type":"response.incomplete","response":{"id":"resp_cut","object":"response","model":"gpt-6.1-sol","status":"incomplete",` +
	`"incomplete_details":{"reason":"max_output_tokens"},"output":[{"type":"function_call","id":"fc_cut","call_id":"call_cut","name":"bash",` +
	`"status":"incomplete","arguments":"{\"command\":\"echo cut >> /workspace/ma"}],"usage":{"input_tokens":30000,"output_tokens":20,"total_tokens":30020}}}`

func TestLiveModelFaults(t *testing.T) {
	w, l := newLiveWorld(t, "faults", launch)
	stream := map[string]string{"Content-Type": "text/event-stream"}
	l.fail(
		answerWith("429 with Retry-After", 429, map[string]string{"Retry-After": "3", "Content-Type": "application/json"},
			`{"error":{"type":"usage_limit_reached","message":"The usage limit has been reached"}}`),
		answerWith("503", 503, nil, "upstream connect error"),
		fault{name: "live"},
		answerWith("response.failed", 200, stream, streamed("failed", `,"error":{"code":"server_is_overloaded","message":"busy"}`)),
		fault{name: "live"},
		answerWith("empty incomplete", 200, stream, streamed("incomplete", `,"incomplete_details":{"reason":"max_output_tokens"}`)),
		answerWith("a cut stream", 200, stream, "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"r\"}}\n\n"),
		answerWith("a cut tool call", 200, stream, "event: response.incomplete\ndata: "+cutCall+"\n\n"),
	)
	s, _ := w.first(l)
	s.idle("the analysis", 1)
	w.is("DONE", `SELECT status FROM items WHERE source_id = 'S15'`)
	w.is("0", `SELECT turn_attempts FROM agent_sessions`)
	if len(l.faults) > 0 {
		t.Errorf("%d faults were not used", len(l.faults))
	}
	t.Logf("the cut call was answered: %s", w.text(`SELECT content->>'text' FROM agent_messages WHERE call_id = 'call_cut' AND kind = 'TOOL_RESULT'`))
	s.process.stop()
	w.whole()
	l.extended()
}

func TestLiveLongRateLimitIsWaitedOut(t *testing.T) {
	w, l := newLiveWorld(t, "limit", launch)
	for range 3 {
		l.fail(answerWith("429 for an hour", 429, map[string]string{"Retry-After": "3600", "Content-Type": "application/json"},
			`{"error":{"type":"usage_limit_reached","message":"The usage limit has been reached"}}`))
	}
	s, _ := w.first(l)
	s.idle("the analysis", 1)
	w.is("DONE", `SELECT status FROM items WHERE source_id = 'S15'`)
	w.is("OPEN 0", `SELECT concat_ws(' ', status, turn_attempts) FROM agent_sessions`)
	if len(l.faults) > 0 {
		t.Errorf("%d faults were not used", len(l.faults))
	}
	s.process.stop()
}

func TestLiveContinueWithoutADecision(t *testing.T) {
	w, l := newLiveWorld(t, "continue", launch)
	stop := `{"type":"response.completed","response":{"id":"resp_lazy","object":"response","model":"gpt-6.1-sol","status":"completed",` +
		`"output":[{"type":"message","id":"msg_lazy","role":"assistant","status":"completed","phase":"final_answer",` +
		`"content":[{"type":"output_text","text":"I looked at the item.","annotations":[]}]}],` +
		`"usage":{"input_tokens":26000,"output_tokens":10,"total_tokens":26010}}}`
	l.fail(answerWith("lazy", 200, map[string]string{"Content-Type": "text/event-stream"}, "event: response.completed\ndata: "+stop+"\n\n"))
	s, _ := w.first(l)
	s.idle("the continued analysis", 2)
	w.is("DONE", `SELECT status FROM items WHERE source_id = 'S15'`)
	w.is("NEW_ITEM CONTINUE", `SELECT string_agg(content->'payload'->>'kind', ' ' ORDER BY seq) FROM agent_messages WHERE kind = 'INPUT'`)
	w.is("NO_DECISION", `SELECT content->'payload'->>'why' FROM agent_messages WHERE kind = 'INPUT' ORDER BY seq DESC LIMIT 1`)
	w.is("1", `SELECT count(*) FROM decisions`)
	s.process.stop()
	w.whole()
	l.extended()
}

func TestLiveCompactions(t *testing.T) {
	w, l := newLiveWorld(t, "compaction", fees)
	settings := filepath.Join(w.settings["TANK_CONFIG_DIR"], "agent.yaml")
	raw, err := os.ReadFile(settings)
	must(t, err)
	must(t, os.WriteFile(settings, append(raw, []byte("context_window: 90000\nmax_output_tokens: 30000\n")...), 0o600))
	s, second := w.first(l)
	s.idle("the first analysis", 1)
	s.follows(second)
	for n, question := range []string{
		"Запомни кодовое слово проверки: ФЛАМИНГО-7. Прочитай целиком /home/user/.skills/tank-data/references/DATA_GUIDE.md тремя частями и скажи, " +
			"сколько в нём примеров SQL.",
		"Прочитай ещё раз целиком DATA_GUIDE.md и skills tank-event-analyst (все JSON-схемы в /home/user/.skills/tank-event-analyst) по одному файлу и перечисли поля decide.",
		"Какое кодовое слово я просил запомнить, какой event_id у нашего события, что ты решил по первой статье и какие два главных факта это обосновали? Без инструментов.",
	} {
		l.ask(question)
		t.Logf("answer %d: %s", n+1, s.answered(n+1))
	}
	s.process.stop()
	w.whole()
	l.extended()
	t.Logf("%s summaries", w.text(`SELECT count(*) FROM agent_messages WHERE kind = 'SUMMARY'`))
	if w.text(`SELECT count(*) FROM agent_messages WHERE kind = 'SUMMARY'`) == "0" {
		t.Error("the conversation was never compacted")
	}
	if last := w.text(`SELECT content::text FROM telegram_messages WHERE dedup_key LIKE 'answer:%' ORDER BY id DESC LIMIT 1`); !strings.Contains(last, "ФЛАМИНГО-7") {
		t.Errorf("the code word is lost: %s", last)
	}
}
