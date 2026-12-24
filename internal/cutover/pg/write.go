package pg

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/capturedb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
)

const (
	chunkRows  = 500
	heavyChunk = 50

	feedInsertSQL = `INSERT INTO tank.feeds (source_id, feed, cursor, reported_errors, last_poll_at, fast_until, last_ok_at,
  last_error, recent_reads)
VALUES (@source, @feed, @cursor::jsonb, '{}', @polled::timestamptz, @fast::timestamptz, @ok::timestamptz, @error, @reads)
ON CONFLICT DO NOTHING`

	targetInsertSQL = `INSERT INTO tank.capture_targets (event_id, token_id, priority, active_from, expires_at, anchor,
  backfill_status, backfill_reason, backfill_finished_at)
VALUES (@event, @token, @priority, @from::timestamptz, @expires::timestamptz, @anchor::timestamptz, @status, @reason,
  @finished::timestamptz)
ON CONFLICT DO NOTHING`

	messageInsertSQL = `INSERT INTO tank.telegram_messages (direction, kind, dedup_key, chat_id, message_id, reply_to, event_id,
  card_version, item_id, session_id, sheet_id, content, status, wanted_rev, sent_rev, attempts, next_attempt_at, error,
  created_at, sent_at)
VALUES (@direction, @kind, @key, @chat, @message, @reply_to, @event, @version, @item, @session, @sheet, @content::jsonb,
  @status, @wanted, @sent, @attempts, @due::timestamptz, @error, @created::timestamptz, @sent_at::timestamptz)
ON CONFLICT DO NOTHING`

	storedInputsSQL = `SELECT session_id || ' ' || dedup_key FROM tank.agent_messages WHERE dedup_key IS NOT NULL`

	messageIDsSQL = `SELECT dedup_key, id FROM tank.telegram_messages WHERE dedup_key = ANY(@keys)`
)

type writer struct {
	*Converter
	plan     *plan
	inserted map[string]int
}

func insertChunks[T any](
	ctx context.Context, w *writer, name string, size int, all []T, insert func(ctx context.Context, tx store.Tx, chunk []T) (int, error),
) error {
	for chunk := range slices.Chunk(all, size) {
		added := 0
		err := w.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) (err error) {
			added, err = insert(ctx, tx, chunk)
			return err
		})
		if err != nil {
			return errors.Join(errors.New("Conversion of "+name+" failed"), err)
		}
		w.inserted[name] += added
		if err := w.stop(name + " part"); err != nil {
			return err
		}
	}
	return w.stop(name)
}

func (c *Converter) stop(step string) error {
	if c.after == nil {
		return nil
	}
	return c.after(step)
}

func each[T any](insert func(ctx context.Context, tx store.Tx, one T) (bool, error)) func(context.Context, store.Tx, []T) (int, error) {
	return func(ctx context.Context, tx store.Tx, chunk []T) (int, error) {
		added := 0
		for _, one := range chunk {
			done, err := insert(ctx, tx, one)
			if err != nil {
				return added, err
			}
			if done {
				added++
			}
		}
		return added, nil
	}
}

func missing[T any](
	ctx context.Context, w *writer, sql string, all []T, key func(T) string,
) ([]T, error) {
	stored, err := store.Collect[string](ctx, w.Store, sql, nil)
	if err != nil {
		return nil, err
	}
	known := make(map[string]bool, len(stored))
	for _, id := range stored {
		known[id] = true
	}
	return slices.DeleteFunc(slices.Clone(all), func(one T) bool { return known[key(one)] }), nil
}

func always[T any](add func(ctx context.Context, tx store.Tx, one T) error) func(context.Context, store.Tx, T) (bool, error) {
	return func(ctx context.Context, tx store.Tx, one T) (bool, error) {
		err := add(ctx, tx, one)
		return err == nil, err
	}
}

func (c *Converter) write(ctx context.Context, p *plan) (map[string]int, error) {
	w := &writer{Converter: c, plan: p, inserted: map[string]int{}}
	steps := []func(context.Context) error{
		w.events, w.sessions, w.items, w.readings, w.analyses, w.cards, w.calls, w.watches, w.sheets, w.telegram, w.inputs,
		w.targets, w.supply, w.feeds,
	}
	for _, step := range steps {
		if err := step(ctx); err != nil {
			return w.inserted, err
		}
	}
	return w.inserted, nil
}

func (w *writer) events(ctx context.Context) error {
	left, err := missing(ctx, w, `SELECT event_id FROM tank.events`, w.plan.events, func(e rows.Event) string { return e.EventID })
	if err != nil {
		return err
	}
	return insertChunks(ctx, w, "events", chunkRows, left, each(always(eventsdb.Insert)))
}

func (w *writer) sessions(ctx context.Context) error {
	left, err := missing(ctx, w, `SELECT session_id FROM tank.agent_sessions`, w.plan.sessions,
		func(s rows.Session) string { return s.SessionID })
	if err != nil {
		return err
	}
	return insertChunks(ctx, w, "agent_sessions", chunkRows, left, each(always(agentdb.AddSession)))
}

func (w *writer) items(ctx context.Context) error {
	left, err := missing(ctx, w, `SELECT item_id FROM tank.items`, w.plan.items,
		func(i plannedItem) string { return i.row.ItemID })
	if err != nil {
		return err
	}
	return insertChunks(ctx, w, "items", chunkRows, left, func(ctx context.Context, tx store.Tx, chunk []plannedItem) (int, error) {
		full, err := w.fullItems(ctx, tx, chunk)
		if err != nil {
			return 0, err
		}
		return each(newsdb.Insert)(ctx, tx, full)
	})
}

func (c *Converter) fullItems(ctx context.Context, q store.Querier, chunk []plannedItem) ([]rows.Item, error) {
	var ids []string
	for _, item := range chunk {
		if item.content == nil {
			ids = append(ids, item.row.ItemID)
		}
	}
	old, err := fullDocuments(ctx, q, "ingest.source_items", ids)
	if err != nil {
		return nil, err
	}
	full := make([]rows.Item, len(chunk))
	for i, item := range chunk {
		full[i] = item.row
		if item.content == nil {
			full[i] = fillItem(item.row, old[item.row.ItemID])
		}
	}
	return full, nil
}

func fullDocuments(ctx context.Context, q store.Querier, table string, ids []string) (map[string]record.Record, error) {
	if len(ids) == 0 {
		return map[string]record.Record{}, nil
	}
	type row struct {
		StorageKey string
		Document   record.Record
	}
	found, err := store.Collect[row](ctx, q, "SELECT storage_key, document FROM "+table+" WHERE storage_key = ANY(@ids)",
		pgx.NamedArgs{"ids": ids})
	if err != nil {
		return nil, err
	}
	index := make(map[string]record.Record, len(found))
	for _, one := range found {
		index[one.StorageKey] = one.Document
	}
	return index, nil
}

func (w *writer) readings(ctx context.Context) error {
	left, err := missing(ctx, w, `SELECT reading_id FROM tank.event_items`, w.plan.readings,
		func(r rows.Reading) string { return r.ReadingID })
	if err != nil {
		return err
	}
	return insertChunks(ctx, w, "event_items", chunkRows, left, each(always(eventsdb.AddReading)))
}

func (w *writer) analyses(ctx context.Context) error {
	left, err := missing(ctx, w, `SELECT analysis_id FROM tank.token_analyses`, w.plan.analyses,
		func(a plannedAnalysis) string { return a.row.AnalysisID })
	if err != nil {
		return err
	}
	return insertChunks(ctx, w, "token_analyses", heavyChunk, left,
		func(ctx context.Context, tx store.Tx, chunk []plannedAnalysis) (int, error) {
			full, refused, err := fullAnalyses(ctx, tx, chunk)
			if err != nil {
				return 0, err
			}
			if len(refused) > 0 {
				return 0, refusal(refused)
			}
			return each(always(eventsdb.AddAnalysis))(ctx, tx, full)
		})
}

func fullAnalyses(ctx context.Context, q store.Querier, chunk []plannedAnalysis) (full []rows.Analysis, refused []Finding, err error) {
	var ids, decided []string
	for _, analysis := range chunk {
		ids = append(ids, analysis.row.AnalysisID)
		if analysis.decision != "" {
			decided = append(decided, analysis.decision)
		}
	}
	truths, err := fullDocuments(ctx, q, "ana.market_truth", ids)
	if err != nil {
		return nil, nil, err
	}
	decisions, err := fullDocuments(ctx, q, "ana.decisions", decided)
	if err != nil {
		return nil, nil, err
	}
	for _, analysis := range chunk {
		row, reason := fillAnalysis(analysis.row, truths[analysis.row.AnalysisID], decisions[analysis.decision])
		if reason != "" {
			refused = append(refused, Finding{Table: "ana.market_truth", ID: analysis.row.AnalysisID, Reason: reason})
			continue
		}
		full = append(full, row)
	}
	return full, refused, nil
}

func (w *writer) cards(ctx context.Context) error {
	left, err := missing(ctx, w, `SELECT event_id || ':' || version FROM tank.cards`, w.plan.cards,
		func(c plannedCard) string { return cardKey(c.row.EventID, int64(c.row.Version)) })
	if err != nil {
		return err
	}
	return insertChunks(ctx, w, "cards", heavyChunk, left, func(ctx context.Context, tx store.Tx, chunk []plannedCard) (int, error) {
		full, err := w.plan.fullCards(ctx, tx, chunk)
		if err != nil {
			return 0, err
		}
		return each(always(eventsdb.AddCard))(ctx, tx, full)
	})
}

func (p *plan) fullCards(ctx context.Context, q store.Querier, chunk []plannedCard) ([]rows.Card, error) {
	keys := make([]string, len(chunk))
	for i, card := range chunk {
		keys[i] = card.key
	}
	alerts, err := fullDocuments(ctx, q, "out.alerts", keys)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, alert := range alerts {
		ids = append(ids, record.Str(alert, "evidence_bundle_id"))
	}
	slices.Sort(ids)
	bundles, err := fullDocuments(ctx, q, "out.evidence_bundles", ids)
	if err != nil {
		return nil, err
	}
	full := make([]rows.Card, len(chunk))
	for i, card := range chunk {
		alert := alerts[card.key]
		chains, _ := record.Path(bundles[record.Str(alert, "evidence_bundle_id")], "payload", "capture_chains").([]any)
		if full[i], err = fillCard(card.row, alert, chains, p.milestoneWatches(card)); err != nil {
			return nil, err
		}
	}
	return full, nil
}

func (w *writer) calls(ctx context.Context) error {
	return insertChunks(ctx, w, "calls", chunkRows, w.plan.calls, each(eventsdb.OpenCall))
}

func (w *writer) watches(ctx context.Context) error {
	left, err := missing(ctx, w, `SELECT watch_id FROM tank.watches`, w.plan.watches,
		func(x rows.Watch) string { return x.WatchID })
	if err != nil {
		return err
	}
	return insertChunks(ctx, w, "watches", chunkRows, left, each(always(eventsdb.AddWatch)))
}

func (w *writer) sheets(ctx context.Context) error {
	used, _, err := store.One[bool](ctx, w.Store, `SELECT EXISTS (SELECT 1 FROM tank.token_sheets)`, nil)
	if err != nil || used {
		return err
	}
	return insertChunks(ctx, w, "token_sheets", max(len(w.plan.sheets), 1), w.plan.sheets, each(w.sheet))
}

func (w *writer) sheet(ctx context.Context, tx store.Tx, sheet plannedSheet) (bool, error) {
	id, err := telegramdb.AddSheet(ctx, tx, sheet.row)
	if err != nil || sheet.row.Status != rows.SheetProposed {
		return err == nil, err
	}
	content, err := json.Marshal(rows.SheetProposalContent{Caption: sheet.caption})
	if err != nil {
		return false, err
	}
	_, added, err := telegramdb.Enqueue(ctx, tx, rows.TelegramMessage{
		Direction: rows.Out, Kind: rows.TelegramSheetProposal, DedupKey: rows.TelegramKeySheet(id), ChatID: w.plan.opsChat,
		EventID: sheet.row.EventID, SheetID: &id, Content: content, NextAttemptAt: w.Now, CreatedAt: sheet.row.CreatedAt,
	})
	if added {
		w.inserted["telegram_messages"]++
	}
	return err == nil, err
}

func (c *Converter) messageIDs(ctx context.Context, q store.Querier, keys []string) (map[string]int64, error) {
	type row struct {
		DedupKey string
		ID       int64
	}
	found, err := store.Collect[row](ctx, q, messageIDsSQL, pgx.NamedArgs{"keys": keys})
	if err != nil {
		return nil, err
	}
	ids := make(map[string]int64, len(found))
	for _, one := range found {
		ids[one.DedupKey] = one.ID
	}
	return ids, nil
}

func (w *writer) telegram(ctx context.Context) error {
	var first, owned []plannedMessage
	for _, message := range w.plan.messages {
		if message.owner == "" {
			first = append(first, message)
		} else {
			owned = append(owned, message)
		}
	}
	err := insertChunks(ctx, w, "telegram_messages", chunkRows, first, func(ctx context.Context, tx store.Tx, chunk []plannedMessage) (int, error) {
		full := make([]rows.TelegramMessage, len(chunk))
		for i, message := range chunk {
			full[i] = message.row
		}
		return w.insertMessages(ctx, tx, full)
	})
	if err != nil {
		return err
	}
	return insertChunks(ctx, w, "telegram_messages", chunkRows, owned,
		func(ctx context.Context, tx store.Tx, chunk []plannedMessage) (int, error) {
			full, err := w.ownedMessages(ctx, tx, chunk)
			if err != nil {
				return 0, err
			}
			return w.insertMessages(ctx, tx, full)
		})
}

func (w *writer) insertMessages(ctx context.Context, tx store.Tx, all []rows.TelegramMessage) (int, error) {
	keys := make([]string, len(all))
	for i, message := range all {
		keys[i] = message.DedupKey
	}
	stored, err := w.messageIDs(ctx, tx, keys)
	if err != nil {
		return 0, err
	}
	return each(insertMessage)(ctx, tx, slices.DeleteFunc(all, func(m rows.TelegramMessage) bool {
		_, known := stored[m.DedupKey]
		return known
	}))
}

func (c *Converter) ownedMessages(ctx context.Context, q store.Querier, chunk []plannedMessage) ([]rows.TelegramMessage, error) {
	keys := make([]string, len(chunk))
	for i, message := range chunk {
		keys[i] = message.owner
	}
	ids, err := c.messageIDs(ctx, q, keys)
	if err != nil {
		return nil, err
	}
	full := make([]rows.TelegramMessage, len(chunk))
	for i, message := range chunk {
		id, ok := ids[message.owner]
		if !ok {
			return nil, errors.New("Telegram message " + message.owner + " was not converted")
		}
		if full[i], err = message.owned(id); err != nil {
			return nil, err
		}
	}
	return full, nil
}

func (m plannedMessage) owned(id int64) (rows.TelegramMessage, error) {
	row := m.row
	if m.part == nil {
		row.DedupKey = rows.TelegramKeyDeliveryFailed(id)
		return row, nil
	}
	row.DedupKey = rows.TelegramKeyAnswer(id, m.part.Part)
	content, err := json.Marshal(rows.AnswerContent{
		Text: m.part.Text, Entities: m.part.Entities, Question: id, Part: m.part.Part, Parts: m.part.Parts,
	})
	row.Content = content
	return row, err
}

func insertMessage(ctx context.Context, tx store.Tx, m rows.TelegramMessage) (bool, error) {
	var content any
	if len(m.Content) > 0 {
		content = json.RawMessage(store.CleanJSON(m.Content))
	}
	var failure *string
	if m.Error != nil {
		failure = ptr(store.CleanText(*m.Error))
	}
	changed, err := store.Affected(ctx, tx, messageInsertSQL, pgx.NamedArgs{
		"direction": string(m.Direction), "kind": string(m.Kind), "key": m.DedupKey, "chat": m.ChatID, "message": m.MessageID,
		"reply_to": m.ReplyTo, "event": m.EventID, "version": m.CardVersion, "item": m.ItemID, "session": m.SessionID,
		"sheet": m.SheetID, "content": content, "status": string(m.Status), "wanted": m.WantedRev, "sent": m.SentRev,
		"attempts": m.Attempts, "due": m.NextAttemptAt, "error": failure, "created": m.CreatedAt, "sent_at": m.SentAt,
	})
	return changed > 0, err
}

func (w *writer) inputs(ctx context.Context) error {
	return insertChunks(ctx, w, "agent_messages", chunkRows, w.plan.inputs,
		func(ctx context.Context, tx store.Tx, chunk []plannedInput) (int, error) {
			full, err := w.fullInputs(ctx, tx, chunk)
			if err != nil {
				return 0, err
			}
			known, err := store.Collect[string](ctx, tx, storedInputsSQL, nil)
			if err != nil {
				return 0, err
			}
			return each(agentdb.AddInput)(ctx, tx, slices.DeleteFunc(full, func(m rows.Message) bool {
				return slices.Contains(known, m.SessionID+" "+*m.DedupKey)
			}))
		})
}

func (c *Converter) fullInputs(ctx context.Context, q store.Querier, chunk []plannedInput) ([]rows.Message, error) {
	var keys []string
	for _, input := range chunk {
		if input.question != "" {
			keys = append(keys, input.question)
		}
	}
	ids, err := c.messageIDs(ctx, q, keys)
	if err != nil {
		return nil, err
	}
	full := make([]rows.Message, len(chunk))
	for i, input := range chunk {
		full[i] = input.row
		payload := input.payload
		if input.question != "" {
			id, ok := ids[input.question]
			if !ok {
				return nil, errors.New("Telegram message " + input.question + " was not converted")
			}
			question, _ := payload.(rows.QuestionPayload)
			question.QuestionID = id
			payload, full[i].DedupKey = question, ptr(contracts.KeyQuestion(id))
		}
		if full[i].Content, err = inputContent(payload); err != nil {
			return nil, err
		}
	}
	return full, nil
}

func inputContent(payload any) (json.RawMessage, error) {
	var raw json.RawMessage
	var err error
	if fields, ok := payload.(record.Record); ok {
		raw, err = record.Dumps(fields, record.CanonicalStyle)
	} else {
		raw, err = json.Marshal(payload)
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(rows.InputContent{Payload: raw})
}

func (w *writer) targets(ctx context.Context) error {
	return insertChunks(ctx, w, "capture_targets", chunkRows, w.plan.targets, each(
		func(ctx context.Context, tx store.Tx, t rows.Target) (bool, error) {
			changed, err := store.Affected(ctx, tx, targetInsertSQL, pgx.NamedArgs{
				"event": t.EventID, "token": t.TokenID, "priority": t.Priority, "from": t.ActiveFrom, "expires": t.ExpiresAt,
				"anchor": t.Anchor, "status": string(t.BackfillStatus), "reason": t.BackfillReason, "finished": t.BackfillFinishedAt,
			})
			return changed > 0, err
		}))
}

func (w *writer) supply(ctx context.Context) error {
	left, err := missing(ctx, w, `SELECT token_id || '|' || kind || '|' || chain || '|' || (extract(epoch FROM ts) * 1000000)::bigint FROM tank.supply_obs`,
		w.plan.supply, func(s rows.SupplyObs) string {
			return strings.Join([]string{s.TokenID, string(s.Kind), s.Chain, strconv.FormatInt(s.TS.UnixMicro(), 10)}, "|")
		})
	if err != nil {
		return err
	}
	return insertChunks(ctx, w, "supply_obs", chunkRows, left, each(always(capturedb.AddSupply)))
}

func (w *writer) feeds(ctx context.Context) error {
	return insertChunks(ctx, w, "feeds", chunkRows, w.plan.feeds, each(
		func(ctx context.Context, tx store.Tx, f rows.Feed) (bool, error) {
			changed, err := store.Affected(ctx, tx, feedInsertSQL, pgx.NamedArgs{
				"source": f.SourceID, "feed": f.Feed, "cursor": f.Cursor, "polled": f.LastPollAt, "fast": f.FastUntil,
				"ok": f.LastOkAt, "error": f.LastError, "reads": f.RecentReads,
			})
			return changed > 0, err
		}))
}
