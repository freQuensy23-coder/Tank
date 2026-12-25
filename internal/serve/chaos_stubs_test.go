//go:build docker && chaos

package serve_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type stormToken struct{ entity, id, symbol, name string }

var (
	stormTokens = []stormToken{
		{"uniswap", "uniswap:UNI", "UNI", "Uniswap"}, {"aave", "aave:AAVE", "AAVE", "Aave"}, {"curve", "curve:CRV", "CRV", "Curve"},
		{"morpho", "morpho:MORPHO", "MORPHO", "Morpho"}, {"ondo", "ondo:ONDO", "ONDO", "Ondo"}, {"ethena", "ethena:ENA", "ENA", "Ethena"},
		{"euler", "euler:EUL", "EUL", "Euler"}, {"pancakeswap", "pancakeswap:CAKE", "CAKE", "PancakeSwap"},
	}
	storyNumber = regexp.MustCompile(`story #(\d+)`)
	topicNumber = regexp.MustCompile(`topic T(\d+)`)
	allFaults   = []string{"500", "503", "429", "garbage", "array", "reset", "lost", "hang", "slow", "empty"}
)

func classOf(host string, req *http.Request) string {
	switch {
	case host == "api.telegram.org":
		if path.Base(req.URL.Path) == "getUpdates" {
			return "updates"
		}
		return "telegram"
	case host == codexHost, strings.Contains(host, "openai.com"):
		return "model"
	case strings.HasSuffix(host, ".services.ai.azure.com"):
		return "classify"
	case strings.Contains(host, "firecrawl"):
		return "search"
	case req.URL.Path == "/feed/":
		return "feed"
	case host == company || host == paper:
		return "article"
	}
	return "capture"
}

func hangUp(out http.ResponseWriter) {
	hijacker, ok := out.(http.Hijacker)
	if !ok {
		panic(http.ErrAbortHandler)
	}
	conn, _, err := hijacker.Hijack()
	if err == nil {
		_ = conn.Close()
	}
}

type recorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *recorder) Header() http.Header { return r.header }
func (r *recorder) WriteHeader(status int) {
	r.status = status
}
func (r *recorder) Write(p []byte) (int, error) { return r.body.Write(p) }

func (s *storm) serve(out http.ResponseWriter, req *http.Request) {
	host := req.Header.Get(hostHeader)
	class := classOf(host, req)
	fault := ""
	s.lock.Lock()
	if share := s.faults[class]; share > 0 && s.random.Float64() < share {
		kinds := s.kinds
		if len(kinds) == 0 {
			kinds = allFaults
		}
		fault = kinds[s.random.IntN(len(kinds))]
		s.hurt[class+" "+fault]++
	}
	s.lock.Unlock()
	switch fault {
	case "500", "503":
		status, _ := strconv.Atoi(fault)
		http.Error(out, `{"ok":false,"error":{"message":"broken"}}`, status)
		return
	case "429":
		out.Header().Set("Retry-After", "3")
		out.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(out, `{"ok":false,"error_code":429,"description":"Too Many Requests: retry after 3","parameters":{"retry_after":3},"error":{"message":"slow down","code":"rate_limit_exceeded"}}`)
		return
	case "garbage":
		_, _ = io.WriteString(out, `{"ok":true,"result":{"mess`)
		return
	case "array":
		_, _ = io.WriteString(out, `[1,2,"x",null]`)
		return
	case "empty":
		return
	case "reset":
		hangUp(out)
		return
	case "hang":
		select {
		case <-req.Context().Done():
		case <-time.After(12 * time.Second):
		}
		hangUp(out)
		return
	case "slow":
		time.Sleep(s.between(200*time.Millisecond, 1500*time.Millisecond))
	}
	kept := &recorder{header: out.Header(), status: http.StatusOK}
	s.answer(kept, req, host, class, fault == "lost")
	if fault == "lost" {
		hangUp(out)
		return
	}
	out.WriteHeader(kept.status)
	_, _ = out.Write(kept.body.Bytes())
}

func (s *storm) answer(out http.ResponseWriter, req *http.Request, host, class string, lost bool) {
	switch class {
	case "telegram", "updates":
		s.chat(out, req, lost)
	case "model":
		if strings.Contains(host, "openai.com") {
			s.refreshTokens(out)
			return
		}
		s.think(out, req)
	case "classify":
		s.judge(out, req)
	case "search":
		_, _ = io.WriteString(out, `{"success":true,"data":{"web":[{"url":"https://tether.io/news/fee","title":"Fee switch","description":"A fee switch."}]},"creditsUsed":2}`)
	case "feed", "article":
		s.press(out, req, host)
	default:
		switch {
		case strings.HasPrefix(req.URL.Path, "/streams"):
			_, _ = fmt.Fprintf(out, `{"now":%q,"streams":[]}`, s.clock.Now().Format(time.RFC3339))
		case strings.HasPrefix(req.URL.Path, "/repair"):
			_, _ = io.WriteString(out, `{"instruments":{}}`)
		default:
			http.NotFound(out, req)
		}
	}
}

func (s *storm) refreshTokens(out http.ResponseWriter) {
	token := "FAKE." + base64.RawURLEncoding.EncodeToString([]byte(`{"exp":`+accessTime+`}`)) + ".FAKE_SIGNATURE"
	_, _ = fmt.Fprintf(out, `{"access_token":%q,"refresh_token":"FAKE-refresh","id_token":%q}`, token, token)
}

func (s *storm) press(out http.ResponseWriter, req *http.Request, host string) {
	s.lock.Lock()
	all := slices.Clone(s.published[host])
	s.lock.Unlock()
	if req.URL.Path != "/feed/" {
		for _, one := range all {
			if strings.HasSuffix(one.link, req.URL.Path) {
				out.Header().Set("Content-Type", "text/html")
				_, _ = fmt.Fprintf(out, "<html><head><title>%s</title></head><body><article><p>%s</p></article></body></html>", one.title, one.text)
				return
			}
		}
		http.NotFound(out, req)
		return
	}
	out.Header().Set("Content-Type", "application/rss+xml")
	_, _ = io.WriteString(out, `<?xml version="1.0"?><rss version="2.0"><channel><title>News</title>`)
	for _, one := range slices.Backward(all[max(0, len(all)-keptEntries):]) {
		_, _ = fmt.Fprintf(out, "<item><title>%s</title><link>%s</link><guid>%s</guid><description>%s</description></item>",
			one.title, one.link, one.link, one.text)
	}
	_, _ = io.WriteString(out, "</channel></rss>")
}

func relevant(n int) bool { return n%4 == 0 }

func (s *storm) judge(out http.ResponseWriter, req *http.Request) {
	raw, _ := io.ReadAll(req.Body)
	var given struct {
		Questions map[string]any `json:"questions"`
	}
	if json.Unmarshal(raw, &given) != nil || len(given.Questions) != 1 {
		s.problem("Decision-1 was asked %d questions", len(given.Questions))
		return
	}
	for name := range given.Questions {
		score := 0.03
		if name == "relevant" {
			if n := numberIn(string(raw), storyNumber); relevant(n) {
				score = 0.97
			}
		} else if topics := topicNumber.FindAllStringSubmatch(string(raw), -1); len(topics) > 1 && topics[0][1] == topics[len(topics)-1][1] {
			score = 0.95
		}
		_, _ = fmt.Fprintf(out, `{"model":"microsoft-decision-1","answers":{%q:{"type":"noul","noul":%g}},"usage":{"input_tokens":10,"output_tokens":1}}`, name, score)
	}
}

func numberIn(text string, pattern *regexp.Regexp) int {
	found := pattern.FindStringSubmatch(text)
	if found == nil {
		return -1
	}
	n, _ := strconv.Atoi(found[1])
	return n
}

func (s *storm) chat(out http.ResponseWriter, req *http.Request, lost bool) {
	method := path.Base(req.URL.Path)
	raw, _ := io.ReadAll(req.Body)
	body := object{}
	_ = json.Unmarshal(raw, &body)
	to, _ := body["chat_id"].(float64)
	if strings.HasPrefix(req.Header.Get("Content-Type"), "multipart/") {
		if err := formOf(req, raw, &to); err != nil {
			s.problem("a form cannot be read: %v", err)
		}
	}
	result := "true"
	switch {
	case method == "getUpdates":
		offset, _ := body["offset"].(float64)
		result = s.letters(req, int64(offset))
	case method == "getMe":
		result = fmt.Sprintf(`{"id":%d}`, botID)
	case strings.HasPrefix(method, "edit"):
		s.lock.Lock()
		s.edits++
		s.lock.Unlock()
	case strings.HasPrefix(method, "send") && method != "sendChatAction":
		s.lock.Lock()
		id := 5000 + int64(len(s.delivered))
		s.delivered = append(s.delivered, delivery{
			id: id, chat: int64(to), method: method, text: string(raw), ambiguous: lost, generation: s.generation,
		})
		s.lock.Unlock()
		result = fmt.Sprintf(`{"message_id":%d,"date":1}`, id)
	}
	_, _ = io.WriteString(out, `{"ok":true,"result":`+result+`}`)
}

func formOf(req *http.Request, raw []byte, chat *float64) error {
	copied := req.Clone(req.Context())
	copied.Body = io.NopCloser(bytes.NewReader(raw))
	if err := copied.ParseMultipartForm(32 << 20); err != nil {
		return err
	}
	id, err := strconv.ParseFloat(copied.FormValue("chat_id"), 64)
	*chat = id
	return err
}

func (s *storm) letters(req *http.Request, offset int64) string {
	for until := wall.Now().Add(300 * time.Millisecond); req.Context().Err() == nil; time.Sleep(20 * time.Millisecond) {
		var due []object
		s.mu.Lock()
		for _, update := range s.updates {
			if update["update_id"].(int64) >= offset && len(due) < 100 {
				due = append(due, update)
			}
		}
		s.mu.Unlock()
		if len(due) > 0 {
			raw, _ := json.Marshal(due)
			return string(raw)
		}
		if wall.Now().After(until) {
			break
		}
	}
	return "[]"
}

type step struct{ tool, arguments string }

func (s *storm) think(out http.ResponseWriter, req *http.Request) {
	raw, _ := io.ReadAll(req.Body)
	var given request
	if err := json.Unmarshal(raw, &given); err != nil {
		s.problem("the model request is not readable: %v", err)
		return
	}
	s.mu.Lock()
	s.asked++
	number := s.asked
	s.mu.Unlock()
	kind, _, made := given.turn()
	next, text := s.script(given, kind, made)
	var answers []any
	for i, one := range next {
		answers = append(answers, object{
			"type": "function_call", "id": fmt.Sprintf("fc_%d_%d_%d", s.generation, number, i),
			"call_id": fmt.Sprintf("call_%d_%d", number, i), "name": one.tool, "status": "completed", "arguments": one.arguments,
		})
	}
	if len(answers) == 0 {
		answers = append(answers, object{
			"type": "message", "id": fmt.Sprintf("msg_%d", number), "role": "assistant", "status": "completed", "phase": "final_answer",
			"content": []any{object{"type": "output_text", "text": text, "annotations": []any{}}},
		})
	}
	response, _ := json.Marshal(object{"type": "response.completed", "response": object{
		"id": fmt.Sprintf("resp_%d", number), "object": "response", "model": "gpt-6.1-sol", "status": "completed", "output": answers,
		"usage": object{"input_tokens": 100, "output_tokens": 10, "total_tokens": 110},
	}})
	out.Header().Set("Content-Type", "text/event-stream")
	_, _ = fmt.Fprintf(out, "event: response.completed\ndata: %s\n\n", response)
}

func (r request) lastText() string {
	for _, one := range slices.Backward(r.Input) {
		if one.Role == "user" {
			return plain(one.Content)
		}
	}
	return ""
}

func (r request) story() int {
	if n := numberIn(r.lastText(), storyNumber); n >= 0 {
		return n
	}
	for _, one := range slices.Backward(r.Input) {
		if n := numberIn(plain(one.Content), storyNumber); one.Role == "user" && n >= 0 {
			return n
		}
	}
	return 0
}

func (s *storm) plan(kind, text string, n int) []string {
	whole := []string{"web_search", "record_event", "set_assessment", "set_beneficiaries", "get_market_truth", "get_decision", "publish_card"}
	switch kind {
	case "NEW_ITEM":
		switch n / 4 % 10 {
		case 0, 1:
			return []string{"no_event"}
		case 2:
			return []string{"record_event"}
		case 3:
			return nil
		case 4:
			return append(slices.Clone(whole), "schedule_milestone")
		}
		return whole
	case "COMPLETION_REMINDER":
		if strings.Contains(text, "ASSESSMENT") {
			return []string{"set_assessment"}
		}
		if strings.Contains(text, "ITEM_ADDED") {
			return []string{"add_observation"}
		}
		return []string{"no_event"}
	case "ITEM_ADDED":
		if n%3 == 0 {
			return nil
		}
		return []string{"add_observation", "publish_update"}
	case "CONDITION_FIRED", "MILESTONE", "CALL_EXPIRED":
		return []string{"get_event", "publish_update"}
	case "RESEARCH":
		switch n % 4 {
		case 0:
			return []string{"set_watch_condition", "set_wake_schedule", "publish_research"}
		case 1:
			return []string{"set_watch_condition", "publish_research"}
		case 2:
			return nil
		}
		return []string{"publish_research"}
	case "SCHEDULE_WAKE":
		if n%8 == 0 {
			return []string{"post_finding"}
		}
		return nil
	case "QUESTION":
		switch len(text) % 4 {
		case 0:
			return []string{"bash"}
		case 1:
			return []string{"bash", "send_telegram_file"}
		}
	}
	return nil
}

var aliases = map[string]string{"no_event": "record_event", "publish_update": "publish_card"}

func (s *storm) script(r request, kind string, made []call) ([]step, string) {
	text, n := r.lastText(), r.story()
	var left []step
	for _, name := range s.plan(kind, text, n) {
		tool := name
		if known := aliases[name]; known != "" {
			tool = known
		}
		at := slices.IndexFunc(made, func(c call) bool { return c.tool == tool && !strings.Contains(c.output, interrupted) })
		if at < 0 {
			left = append(left, step{tool, s.fill(name, n)})
			continue
		}
		if output := made[at].output; tool != "publish_card" && (strings.Contains(output, `"error":`) || strings.HasPrefix(output, "Error")) {
			s.lock.Lock()
			s.refusals[kind+" "+tool+" "+output[:min(len(output), 160)]]++
			s.lock.Unlock()
		}
	}
	if len(made) > 40 {
		return nil, "I give up"
	}
	if len(left) > 0 {
		return left[:1], ""
	}
	if kind == "QUESTION" && len(text)%4 == 2 {
		return nil, strings.Repeat("A long answer about the fee switch. ", 300)
	}
	return nil, "Done with " + kind
}

func (s *storm) moment(after time.Duration) string {
	return s.clock.Now().Add(after).UTC().Truncate(time.Second).Format(time.RFC3339)
}

func (s *storm) fact(n int) string {
	return s.read(`SELECT e.facts->0->>'fact_id' FROM event_items e JOIN items i USING (item_id) WHERE i.title LIKE $1 AND e.link = 'ORIGIN' LIMIT 1`,
		fmt.Sprintf("%%story #%d topic%%", n))
}

func (s *storm) fill(name string, n int) string {
	token := stormTokens[max(n, 0)%len(stormTokens)]
	made := object{}
	published := object{"value": s.moment(-time.Minute), "precision": "EXACT", "quote": nil, "basis": "Company post"}
	switch name {
	case "web_search":
		made = object{"query": token.name + " fee switch"}
	case "bash":
		made = object{"command": `mkdir -p /mnt/session/outputs; echo report > /mnt/session/outputs/report.txt; echo done`}
	case "send_telegram_file":
		made = object{"filename": "report.txt", "caption": "The report"}
	case "no_event":
		made = noEvent()
		made["public_at"] = published
	case "record_event":
		made = object{
			"is_event": true, "statement": fmt.Sprintf("%s launches a fee switch, topic T%d", token.name, n%(3*len(stormTokens))), "certainty": "HIGH",
			"certainty_reason": "The company says so", "entities": []any{}, "token_ids": []any{token.id},
			"freshness": "FRESH", "next_milestone": nil, "event_time": object{"value": nil, "precision": "UNKNOWN", "quote": nil},
			"public_at": published, "checked_sources": []any{"https://tether.io/news/fee"},
			"claims": []any{object{
				"type": "FACT", "state_claim": nil, "quote": "is going live", "subject": token.name,
				"predicate": "launches", "object": "fee switch", "directionality": "BOTH", "evidence_class": "PRIMARY_FACT", "verified": true,
			}},
		}
	case "add_observation":
		made = object{"link": "CORROBORATION", "claims": []any{}, "freshness": "FRESH", "public_at": published}
	case "set_assessment":
		dims := object{}
		for _, dimension := range []string{
			"economic_directness", "magnitude", "permanence", "distribution_expansion", "mechanical_flows", "surprise", "implementation",
		} {
			dims[dimension] = object{"value": nil, "reason": "NOT_SUPPORTED", "rationale": "Why", "evidence": []any{}}
		}
		class := []string{"MAJOR", "MATERIAL", "STRUCTURAL_SHOCK"}[n/4%3]
		made = object{"assessment": object{"class": class, "dims": dims, "class_reasons": []any{"New flow"}, "impact_horizon": object{
			"impact_start": "WEEKS", "ramp_shape": "GRADUAL", "dependencies": []any{}, "time_to_materiality": "Unknown", "timing_confidence": "LOW",
		}}}
	case "set_beneficiaries":
		reasons := object{}
		for _, layer := range []string{
			"ISSUER_PRODUCT", "VENUE_DEX", "SETTLEMENT_L1_L2", "LIQUIDITY_EXECUTION", "LENDING_COLLATERAL", "ORACLE_DATA",
			"INTEROPERABILITY", "CUSTODY_COMPLIANCE",
		} {
			reasons[layer] = "None found"
		}
		made = object{"layer_reasons": reasons, "edges": []any{object{
			"entity_id": token.entity, "token_id": token.id, "role": "PRIMARY", "layer": "VENUE_DEX", "direction": "POSITIVE",
			"causal_chain": "More fees", "directionality": "BOTH", "exposure_score": 4, "edge_certainty": "HIGH", "evidence": []any{s.fact(n)},
		}}}
	case "get_market_truth":
		made = object{"token_ids": []any{token.id}}
	case "get_decision":
		made = object{"token_id": token.id}
	case "set_watch_condition":
		made = object{"action": "ARM", "review_at": s.moment(s.between(time.Hour, 36*time.Hour)), "review_question": "Is it confirmed?", "expires_in_hours": 48}
	case "set_wake_schedule":
		made = object{"action": "SET", "every_minutes": 240 + 60*s.pick(8), "question": "Is the switch confirmed?", "expires_in_hours": 24}
	case "publish_research":
		made = object{
			"what_happened": token.name + " says the fee switch is live.", "size": "Unknown: the fee of a day is not published.",
			"mechanism": "Fees buy the token.", "market": "No move before the post.", "unknown": "The first fee day.",
			"verdict": "Important if the fees are paid.", "not_verified": "The size of the fees.", "watch_plan": "A review and a schedule.",
			"more": nil,
		}
	case "post_finding":
		made = object{"text": fmt.Sprintf("%s: the fee switch is still not confirmed, check %d.", token.name, s.pick(1<<30))}
	case "schedule_milestone":
		made = object{"milestone": fmt.Sprintf("VOTE_END_%d", n), "due_at": s.moment(s.between(2*time.Hour, 48*time.Hour)), "source_id": "S21"}
	case "publish_card", "publish_update":
		kind := "FULL"
		if name == "publish_update" {
			kind = "UPDATE"
		}
		made = object{
			"kind": kind, "what": fmt.Sprintf("%s launches a fee switch, step %d.", token.name, s.pick(1<<30)), "verdict": "The launch is announced",
			"why": []any{"Fees rise", "Holders can vote"},
		}
	}
	raw, _ := json.Marshal(made)
	return string(raw)
}
