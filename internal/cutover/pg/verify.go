package pg

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/items"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	CheckCounts     = "counts"
	CheckReferences = "references"
	CheckFeeds      = "feeds"
	CheckItems      = "items"
	CheckCalls      = "open calls"
	CheckWatches    = "watches"
	CheckInputs     = "waiting inputs"
	CheckQuestions  = "questions"
	CheckUnsent     = "unsent messages"
	CheckSheets     = "sheets"
	CheckLabels     = "labels"
	CheckBaseline   = "feeds read before"
	CheckWithAgent  = "items with the agent"
	CheckIdentity   = "ids and hashes"

	firstEmptyHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	sampleRows     = 50
)

type Fault struct {
	Check   string `json:"check"`
	ID      string `json:"id"`
	Problem string `json:"problem"`
}

type Verification struct {
	Faults []Fault                   `json:"faults"`
	Rows   map[string]map[string]int `json:"rows"`
}

type verifier struct {
	*Converter
	plan   *plan
	q      store.Querier
	faults []Fault
}

type keyed struct {
	Key   string
	Value string
}

func (v *verifier) fault(check, id, problem string) {
	v.faults = append(v.faults, Fault{Check: check, ID: id, Problem: problem})
}

func (v *verifier) equal(check string, want, got []keyed) {
	left, right := map[string][]string{}, map[string][]string{}
	for _, one := range want {
		left[one.Key] = append(left[one.Key], one.Value)
	}
	for _, one := range got {
		right[one.Key] = append(right[one.Key], one.Value)
	}
	for _, key := range sortedKeys(left) {
		slices.Sort(left[key])
		slices.Sort(right[key])
		switch {
		case right[key] == nil:
			v.fault(check, key, "missing in the new schema")
		case !slices.Equal(left[key], right[key]):
			v.fault(check, key, "differs from the old schema")
		}
	}
	for _, key := range sortedKeys(right) {
		if left[key] == nil {
			v.fault(check, key, "not in the old schema")
		}
	}
}

func (v *verifier) read(ctx context.Context, sql string) ([]keyed, error) {
	return store.Collect[keyed](ctx, v.q, sql, nil)
}

func (c *Converter) imported(ctx context.Context, q store.Querier) (map[string]bool, error) {
	ids, err := store.Collect[string](ctx, q, `SELECT DISTINCT session_id FROM tank.agent_messages WHERE seq IS NOT NULL`, nil)
	if err != nil {
		return nil, err
	}
	found := map[string]bool{}
	for _, id := range ids {
		found[id] = true
	}
	return found, nil
}

func (c *Converter) Verify(ctx context.Context) (Verification, error) {
	result := Verification{Faults: []Fault{}}
	err := c.snapshot(ctx, func(ctx context.Context, tx store.Tx) error {
		imported, err := c.imported(ctx, tx)
		if err != nil {
			return err
		}
		withImport := *c
		withImport.Imported = imported
		p, err := withImport.plan(ctx, tx)
		if err != nil {
			return err
		}
		v := &verifier{Converter: &withImport, plan: p, q: tx}
		for _, check := range []func(context.Context) error{
			v.counts, v.references, v.feeds, v.items, v.calls, v.watches, v.inputs, v.questions, v.unsent, v.sheets, v.labels,
			v.baselines, v.withAgent, v.identities,
		} {
			if err := check(ctx); err != nil {
				return err
			}
		}
		result.Rows = p.counts()
		result.Faults = append(result.Faults, v.faults...)
		return nil
	})
	return result, err
}

const countsSQL = `SELECT 'feeds' AS key, count(*)::text AS value, '' AS state FROM tank.feeds
UNION ALL SELECT 'items', count(*)::text, status FROM tank.items GROUP BY status
UNION ALL SELECT 'events', count(*)::text, lifecycle FROM tank.events GROUP BY lifecycle
UNION ALL SELECT 'event_items', count(*)::text, link FROM tank.event_items GROUP BY link
UNION ALL SELECT 'token_analyses', count(*)::text, CASE WHEN action IS NULL THEN 'UNDECIDED' ELSE 'DECIDED' END
  FROM tank.token_analyses GROUP BY 3
UNION ALL SELECT 'cards', count(*)::text, kind FROM tank.cards GROUP BY kind
UNION ALL SELECT 'calls', count(*)::text, coalesce(closed_by, 'OPEN') FROM tank.calls GROUP BY 3
UNION ALL SELECT 'watches', count(*)::text, kind || ' ' || status FROM tank.watches GROUP BY 3
UNION ALL SELECT 'agent_sessions', count(*)::text, status FROM tank.agent_sessions GROUP BY status
UNION ALL SELECT 'agent_messages', count(*)::text, 'WAITING' FROM tank.agent_messages WHERE seq IS NULL HAVING count(*) > 0
UNION ALL SELECT 'token_sheets', count(*)::text, status FROM tank.token_sheets GROUP BY status
UNION ALL SELECT 'telegram_messages', count(*)::text, kind || ' ' || status FROM tank.telegram_messages GROUP BY 3
UNION ALL SELECT 'capture_targets', count(*)::text, backfill_status FROM tank.capture_targets GROUP BY backfill_status
UNION ALL SELECT 'supply_obs', count(*)::text, kind FROM tank.supply_obs GROUP BY kind`

func (v *verifier) counts(ctx context.Context) error {
	type row struct{ Key, Value, State string }
	found, err := store.Collect[row](ctx, v.q, countsSQL, nil)
	if err != nil {
		return err
	}
	var want, got []keyed
	for table, states := range v.plan.counts() {
		for state, count := range states {
			want = append(want, keyed{table + " " + state, strconv.Itoa(count)})
		}
	}
	for _, one := range found {
		if one.Value != "0" {
			got = append(got, keyed{one.Key + " " + one.State, one.Value})
		}
	}
	v.equal(CheckCounts, want, got)
	return nil
}

const danglingSQL = `WITH facts AS (
  SELECT f ->> 'fact_id' AS id FROM tank.event_items, jsonb_array_elements(facts) f)
SELECT 'event_items ' || r.reading_id AS key, 'item ' || (e ->> 'item_id') || ' does not exist' AS value
FROM tank.event_items r, jsonb_array_elements(r.facts) f, jsonb_array_elements(f -> 'evidence') e
WHERE NOT EXISTS (SELECT 1 FROM tank.items i WHERE i.item_id = e ->> 'item_id')
UNION SELECT 'event_items ' || r.reading_id, 'fact ' || f || ' does not exist'
FROM tank.event_items r, jsonb_array_elements(r.contradictions) c, jsonb_array_elements_text(c -> 'fact_ids') f
WHERE f NOT IN (SELECT id FROM facts)
UNION SELECT 'items ' || i.item_id, 'event ' || (i.route ->> 'event_id') || ' does not exist' FROM tank.items i
WHERE i.route ->> 'event_id' <> '' AND NOT EXISTS (SELECT 1 FROM tank.events e WHERE e.event_id = i.route ->> 'event_id')
UNION SELECT 'token_sheets ' || row_number, 'fact ' || f || ' does not exist'
FROM (SELECT fact_ids, row_number() OVER (ORDER BY sheet_id) FROM tank.token_sheets) s, unnest(s.fact_ids) f
WHERE f NOT IN (SELECT id FROM facts)
UNION SELECT 'cards ' || c.event_id || ':' || c.version, 'analysis ' || a || ' does not exist'
FROM tank.cards c, unnest(c.analysis_ids) a WHERE NOT EXISTS (SELECT 1 FROM tank.token_analyses t WHERE t.analysis_id = a)
UNION SELECT 'telegram_messages ' || m.dedup_key, 'question ' || (m.content ->> 'question') || ' does not exist'
FROM tank.telegram_messages m WHERE m.kind = 'ANSWER'
  AND NOT EXISTS (SELECT 1 FROM tank.telegram_messages q WHERE q.kind = 'QUESTION' AND q.id = (m.content ->> 'question')::bigint)`

type waitingInput struct {
	SessionID string
	DedupKey  string
	Content   json.RawMessage
}

func (v *verifier) waitingInputs(ctx context.Context) ([]waitingInput, error) {
	return store.Collect[waitingInput](ctx, v.q,
		`SELECT session_id, dedup_key, content FROM tank.agent_messages WHERE seq IS NULL ORDER BY id`, nil)
}

func (v *verifier) references(ctx context.Context) error {
	var want []keyed
	for _, one := range v.plan.dangling() {
		want = append(want, keyed{one.Table + " " + one.ID, one.Reason})
	}
	got, err := v.read(ctx, danglingSQL)
	if err != nil {
		return err
	}
	inputs, err := v.waitingInputs(ctx)
	if err != nil {
		return err
	}
	known := map[string]map[string]bool{}
	for name, sql := range map[string]string{
		"item_id":           `SELECT item_id FROM tank.items`,
		"event_id":          `SELECT event_id FROM tank.events`,
		"absorbed_event_id": `SELECT event_id FROM tank.events`,
		"session_id":        `SELECT session_id FROM tank.agent_sessions`,
		"question_id":       `SELECT id::text FROM tank.telegram_messages WHERE kind = 'QUESTION'`,
	} {
		ids, err := store.Collect[string](ctx, v.q, sql, nil)
		if err != nil {
			return err
		}
		known[name] = map[string]bool{}
		for _, id := range ids {
			known[name][id] = true
		}
	}
	for _, input := range inputs {
		content, err := record.DecodeRecord(input.Content)
		if err != nil {
			v.fault(CheckReferences, input.SessionID+" "+input.DedupKey, "its content is not a record")
			continue
		}
		payload := record.Map(content, "payload")
		for _, name := range sortedKeys(known) {
			if id := scalar(payload, name); id != "" && !known[name][id] {
				got = append(got, keyed{"agent_messages " + input.SessionID + " " + input.DedupKey, name + " " + id + " does not exist"})
			}
		}
	}
	v.equal(CheckReferences, want, got)
	return nil
}

func (v *verifier) feeds(ctx context.Context) error {
	old, err := store.Collect[string](ctx, v.q, `SELECT storage_key FROM ops.source_checkpoints WHERE storage_key ~ '^S[0-9]{2}:[0-9]+$'`, nil)
	if err != nil {
		return err
	}
	expected := map[string]bool{}
	for _, key := range old {
		source, position, _ := feedPosition(key)
		if feed, ok := v.plan.feedKey(source, position); ok {
			expected[source+" "+feed] = true
		}
	}
	var want, got []keyed
	for _, feed := range v.plan.feeds {
		key := feed.SourceID + " " + feed.Feed
		if expected[key] {
			want = append(want, keyed{key, string(feed.Cursor)})
			delete(expected, key)
		}
	}
	for key := range expected {
		want = append(want, keyed{key, ""})
	}
	found, err := store.Collect[rows.Feed](ctx, v.q, `SELECT * FROM tank.feeds`, nil)
	if err != nil {
		return err
	}
	for _, feed := range found {
		cursor, err := record.Decode(feed.Cursor)
		if err != nil {
			return err
		}
		got = append(got, keyed{feed.SourceID + " " + feed.Feed, canonical(cursor)})
	}
	for i := range want {
		if cursor, err := record.Decode([]byte(want[i].Value)); err == nil {
			want[i].Value = canonical(cursor)
		}
	}
	v.equal(CheckFeeds, want, got)
	return nil
}

func (v *verifier) items(ctx context.Context) error {
	want, err := v.read(ctx, `SELECT item_id AS key, 'STORED' AS value FROM ingest.source_items
UNION SELECT DISTINCT r ->> 'item_id', 'WAITING' FROM ops.source_checkpoints c,
  jsonb_array_elements(CASE jsonb_typeof(c.document -> 'pending_batches') WHEN 'array' THEN c.document -> 'pending_batches' ELSE '[]' END) b,
  jsonb_array_elements(CASE jsonb_typeof(b -> 'rows') WHEN 'array' THEN b -> 'rows' ELSE '[]' END) r
WHERE c.storage_key ~ '^S[0-9]{2}:[0-9]+$' AND r ->> 'item_id' <> ''
  AND NOT EXISTS (SELECT 1 FROM ingest.source_items i WHERE i.item_id = r ->> 'item_id')`)
	if err != nil {
		return err
	}
	want = slices.DeleteFunc(want, func(one keyed) bool { return one.Value == "WAITING" && v.plan.item(one.Key) == nil })
	for i, one := range want {
		want[i].Value = ""
		if item := v.plan.item(one.Key); item != nil {
			want[i].Value = string(item.row.Status) + " " + item.row.SourceID + " " + item.row.ExternalID
		}
	}
	got, err := v.read(ctx, `SELECT item_id AS key, status || ' ' || source_id || ' ' || external_id AS value FROM tank.items`)
	if err != nil {
		return err
	}
	v.equal(CheckItems, want, got)
	return nil
}

func (v *verifier) calls(ctx context.Context) error {
	want, err := v.read(ctx, `SELECT document ->> 'call_id' AS key, (document ->> 'event_id') || ' ' || (document ->> 'token_id') AS value
FROM ana.calls WHERE document ->> 'status' = 'OPEN'`)
	if err != nil {
		return err
	}
	got, err := v.read(ctx, `SELECT call_id AS key, event_id || ' ' || token_id AS value FROM tank.calls WHERE closed_at IS NULL`)
	if err != nil {
		return err
	}
	v.equal(CheckCalls, want, got)
	return nil
}

func (v *verifier) watches(ctx context.Context) error {
	old, err := v.read(ctx, `SELECT document ->> 'cond_id' AS key, document ->> 'status' AS value FROM ana.watch_conditions
WHERE document ->> 'status' = 'ARMED' OR document ->> 'status' = 'FIRED'
  AND coalesce(document ->> 'consumed_by', '') = '' AND coalesce(document ->> 'consumed_at', '') = ''`)
	if err != nil {
		return err
	}
	left := map[string]bool{}
	for _, one := range v.plan.left {
		left[one.ID] = left[one.ID] || one.Table == "ana.watch_conditions"
	}
	want := slices.DeleteFunc(old, func(one keyed) bool { return left[one.Key] })
	for _, watch := range v.plan.watches {
		if watch.Kind == rows.WatchMilestone {
			want = append(want, keyed{watch.WatchID, string(watch.Status)})
		}
	}
	got, err := v.read(ctx, `SELECT watch_id AS key, status AS value FROM tank.watches`)
	if err != nil {
		return err
	}
	v.equal(CheckWatches, want, got)
	return nil
}

func (v *verifier) inputs(ctx context.Context) error {
	planned, err := v.fullInputs(ctx, v.q, v.plan.inputs)
	if err != nil {
		v.fault(CheckInputs, "", err.Error())
		return nil
	}
	found, err := v.waitingInputs(ctx)
	if err != nil {
		return err
	}
	var want, got []keyed
	for _, input := range planned {
		want = append(want, keyed{input.SessionID + " " + *input.DedupKey, string(input.Content)})
	}
	for _, input := range found {
		got = append(got, keyed{input.SessionID + " " + input.DedupKey, string(input.Content)})
	}
	for _, set := range [][]keyed{want, got} {
		for i := range set {
			if content, err := record.Decode([]byte(set[i].Value)); err == nil {
				set[i].Value = canonical(content)
			}
		}
	}
	v.equal(CheckInputs, want, got)
	return nil
}

func (v *verifier) questions(ctx context.Context) error {
	open, err := v.read(ctx, `SELECT document ->> 'question_id' AS key, '' AS value FROM out.user_questions
WHERE coalesce(document ->> 'answer_status', '') = '' AND document ->> 'status' <> 'PROMPTED'`)
	if err != nil {
		return err
	}
	var want, got []keyed
	expected := map[string]bool{}
	for _, one := range open {
		expected[one.Key] = true
	}
	for _, message := range v.plan.messages {
		if message.row.Direction != rows.In {
			continue
		}
		chat, id := strconv.FormatInt(message.row.ChatID, 10), *message.row.MessageID
		question, err := questionID(chat, id)
		if err != nil {
			return err
		}
		if expected[question] || message.row.Status == rows.TelegramNew {
			want = append(want, keyed{message.key, string(message.row.Status)})
			delete(expected, question)
		}
	}
	for _, one := range v.plan.left {
		if one.Table == "out.user_questions" {
			delete(expected, one.ID)
		}
	}
	for _, question := range sortedKeys(expected) {
		v.fault(CheckQuestions, question, "missing in the new schema")
	}
	got, err = v.read(ctx, `SELECT q.dedup_key AS key, q.status AS value FROM tank.telegram_messages q WHERE q.direction = 'IN'
AND (q.status = 'NEW' OR EXISTS (SELECT 1 FROM tank.agent_messages m WHERE m.seq IS NULL AND m.dedup_key = 'telegram:' || q.id)
  OR q.status = 'REFUSED' AND EXISTS (SELECT 1 FROM tank.telegram_messages a WHERE a.dedup_key = 'answer:' || q.id || ':0'
    AND a.status = 'PENDING'))`)
	if err != nil {
		return err
	}
	v.equal(CheckQuestions, want, got)
	return nil
}

func (v *verifier) unsent(ctx context.Context) error {
	var direct, owned []plannedMessage
	for _, message := range v.plan.messages {
		if message.owner != "" {
			owned = append(owned, message)
		} else {
			direct = append(direct, message)
		}
	}
	full, err := v.ownedMessages(ctx, v.q, owned)
	if err != nil {
		v.fault(CheckUnsent, "", err.Error())
		return nil
	}
	for _, message := range direct {
		full = append(full, message.row)
	}
	var want []keyed
	for _, row := range full {
		if row.Direction == rows.Out && row.Status == rows.TelegramPending {
			want = append(want, keyed{row.DedupKey, strconv.FormatInt(row.ChatID, 10)})
		}
	}
	got, err := v.read(ctx, `SELECT dedup_key AS key, chat_id::text AS value FROM tank.telegram_messages
WHERE direction = 'OUT' AND status = 'PENDING' AND kind <> 'SHEET_PROPOSAL'`)
	if err != nil {
		return err
	}
	v.equal(CheckUnsent, want, got)
	return nil
}

func (v *verifier) sheets(ctx context.Context) error {
	want, err := v.read(ctx, `SELECT token_id AS key, 'APPROVED ' || md5(document ->> 'markdown') AS value FROM reg.token_context
UNION ALL SELECT document ->> 'token_id', 'PENDING ' || md5(document ->> 'updated_markdown') FROM reg.token_context_proposals
WHERE document ->> 'status' = 'PENDING'`)
	if err != nil {
		return err
	}
	got, err := v.read(ctx, `SELECT token_id AS key, CASE status WHEN 'APPROVED' THEN 'APPROVED ' ELSE 'PENDING ' END || md5(markdown) AS value
FROM tank.token_sheets`)
	if err != nil {
		return err
	}
	v.equal(CheckSheets, want, got)
	asked, err := v.read(ctx, `SELECT s.sheet_id::text AS key, 'no message asks for a decision' AS value FROM tank.token_sheets s
WHERE s.status = 'PROPOSED' AND NOT EXISTS (SELECT 1 FROM tank.telegram_messages m WHERE m.dedup_key = 'sheet:' || s.sheet_id)`)
	if err != nil {
		return err
	}
	for _, one := range asked {
		v.fault(CheckSheets, one.Key, one.Value)
	}
	return nil
}

func (v *verifier) labels(ctx context.Context) error {
	left := map[string]bool{}
	for _, one := range v.plan.left {
		left[one.ID] = left[one.ID] || one.Table == "qa.reviews"
	}
	cards := map[string]string{}
	for _, card := range v.plan.cards {
		cards[card.key] = cardKey(card.row.EventID, int64(card.row.Version))
	}
	var want []keyed
	for _, old := range v.plan.old.reviews {
		if left[record.Str(old, "review_id")] {
			continue
		}
		subject := record.Str(old, "subject")
		if v.plan.event(subject) == nil {
			subject = cards[cardKey(subject, max(number(old, "version"), 1))]
		}
		want = append(want, keyed{subject, record.Str(old, "label") + " " + record.Str(old, "at")})
	}
	got, err := v.read(ctx, `SELECT event_id AS key, (r ->> 'label') || ' ' || (r ->> 'at') AS value
FROM tank.events, jsonb_array_elements(reviews) r
UNION ALL SELECT event_id || ':' || version, (r ->> 'label') || ' ' || (r ->> 'at') FROM tank.cards, jsonb_array_elements(reviews) r`)
	if err != nil {
		return err
	}
	v.equal(CheckLabels, want, got)
	return nil
}

func (v *verifier) baselines(ctx context.Context) error {
	never := map[string]bool{}
	for _, feed := range v.plan.feeds {
		never[feed.SourceID+" "+feed.Feed] = feed.LastOkAt == nil
	}
	empty, err := v.read(ctx, `SELECT source_id || ' ' || feed AS key, '' AS value FROM tank.feeds WHERE last_ok_at IS NULL ORDER BY 1`)
	if err != nil {
		return err
	}
	for _, feed := range empty {
		if !never[feed.Key] {
			v.fault(CheckBaseline, feed.Key, "last_ok_at is NULL, so the next read would be taken for the first one")
		}
	}
	return nil
}

func (v *verifier) withAgent(ctx context.Context) error {
	stuck, err := v.read(ctx, `SELECT i.item_id AS key, '' AS value FROM tank.items i LEFT JOIN tank.agent_sessions s USING (session_id)
WHERE i.status = 'WITH_AGENT' AND (s.status IS DISTINCT FROM 'OPEN' OR s.turn_started_at IS NULL AND NOT EXISTS (
  SELECT 1 FROM tank.agent_messages m WHERE m.session_id = s.session_id AND m.seq IS NULL)) ORDER BY 1`)
	if err != nil {
		return err
	}
	for _, item := range stuck {
		v.fault(CheckWithAgent, item.Key, "no input waits and no turn can be continued")
	}
	return nil
}

func (v *verifier) identities(ctx context.Context) error {
	sample, err := store.Collect[rows.Item](ctx, v.q, `SELECT item_id, source_id, external_id, feed, url, title, body, content_hash, meta,
  published_at, published_precision, observed_at, status, outcome, duplicate_of, priority, attempts, next_attempt_at, relevance,
  route, scoring_calls, scoring_tokens_in, scoring_tokens_out, scored_at, session_id
FROM (SELECT *, row_number() OVER (PARTITION BY source_id ORDER BY md5(item_id)) AS place FROM tank.items) i
WHERE place <= @most ORDER BY item_id`, pgx.NamedArgs{"most": sampleRows})
	if err != nil {
		return err
	}
	ids := make([]string, len(sample))
	for i, item := range sample {
		ids[i] = item.ItemID
	}
	old, err := fullDocuments(ctx, v.q, "ingest.source_items", ids)
	if err != nil {
		return err
	}
	for _, item := range sample {
		var external any = item.ExternalID
		if source := old[item.ItemID]; source != nil {
			external = source["external_id"]
			if externalID(source) != item.ExternalID {
				v.fault(CheckIdentity, item.ItemID, "its external id is not the one the new code calculates")
			}
			if record.Str(source, "content_hash") != textValue(item.ContentHash) {
				v.fault(CheckIdentity, item.ItemID, "its content hash is not the stored one")
			}
		}
		if item.SourceID == webSource || item.ContentHash == nil {
			continue
		}
		hash, err := items.ContentHash(hashed(item, external))
		if err != nil {
			return err
		}
		if hash != *item.ContentHash && *item.ContentHash != firstEmptyHash {
			v.fault(CheckIdentity, item.ItemID, "its content hash is not the one the new code calculates")
		}
	}
	return nil
}

func textValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func hashed(item rows.Item, external any) record.Record {
	row := record.Record{"source_id": item.SourceID, "external_id": external, "quoted": item.Meta["quoted"]}
	if item.Title != nil {
		row["title"] = *item.Title
	}
	if item.Body != nil {
		row["text"] = *item.Body
	}
	if media, ok := item.Meta[items.MetaMedia]; ok {
		row["media"] = media
	}
	return row
}
