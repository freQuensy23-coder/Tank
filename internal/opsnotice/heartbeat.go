package opsnotice

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
)

const (
	gib = 1 << 30

	numbersSQL = `WITH waiting AS (
	SELECT m.created_at FROM tank.agent_messages m JOIN tank.agent_sessions s USING (session_id)
	WHERE m.seq IS NULL AND s.status <> 'CLOSED'),
news AS (
	SELECT m.created_at, coalesce((SELECT min(a.created_at) FROM tank.agent_messages a
		WHERE a.session_id = m.session_id AND a.kind = 'ASSISTANT' AND a.seq > m.seq),
		CASE WHEN s.status <> 'CLOSED' THEN @now::timestamptz END) AS started_at
	FROM tank.agent_messages m JOIN tank.agent_sessions s USING (session_id)
	WHERE m.kind = 'INPUT' AND m.priority >= @news AND (m.seq IS NULL OR m.created_at >= @now::timestamptz - interval '1 day')),
decided AS (SELECT send, item_id, milestone_id FROM tank.decisions WHERE created_at >= @now::timestamptz - interval '1 day')
SELECT
	(SELECT count(*) FROM decided WHERE item_id IS NOT NULL OR milestone_id IS NOT NULL) AS researched,
	(SELECT count(*) FROM tank.telegram_messages WHERE direction = 'OUT' AND kind = 'ALERT' AND status = 'SENT'
		AND sent_at >= @now::timestamptz - interval '1 day') AS alerts,
	(SELECT count(*) FROM decided WHERE NOT send) AS not_sent,
	greatest(0, extract(epoch FROM (SELECT max(started_at - created_at) FROM news)))::float8 AS longest_wait,
	(SELECT count(DISTINCT token_id) FROM tank.capture_targets
		WHERE expires_at IS NULL OR expires_at > @now::timestamptz) AS hot_tokens,
	(SELECT count(*) FROM tank.items WHERE status = 'NEW') + (SELECT count(*) FROM waiting) AS queued,
	(SELECT count(*) FROM tank.agent_sessions WHERE turn_started_at IS NOT NULL) AS running,
	greatest(0, extract(epoch FROM @now::timestamptz - least(
		(SELECT min(next_attempt_at) FROM tank.items WHERE status = 'NEW'),
		(SELECT min(created_at) FROM waiting),
		(SELECT min(next_attempt_at) FROM tank.telegram_messages WHERE direction = 'OUT' AND status = 'PENDING'))))::float8 AS lag,
	(SELECT count(*) FROM tank.telegram_messages WHERE kind = 'ITEM' AND error IS NOT NULL) AS failed_cards,
	f.calls AS filter_calls, f.tokens_in, f.tokens_out
FROM (SELECT coalesce(sum(scoring_calls), 0)::bigint AS calls, coalesce(sum(scoring_tokens_in), 0)::bigint AS tokens_in,
		coalesce(sum(scoring_tokens_out), 0)::bigint AS tokens_out
	FROM tank.items WHERE scored_at >= date_trunc('day', @now::timestamptz, 'UTC')) f`

	overdueSQL = `SELECT
	EXISTS (SELECT 1 FROM tank.agent_sessions s JOIN tank.agent_messages m USING (session_id)
		WHERE s.status = 'CLOSED' AND s.closed_at < @old::timestamptz)
	OR EXISTS (SELECT 1 FROM tank.token_analyses a WHERE a.created_at < @old::timestamptz)
	OR EXISTS (SELECT 1 FROM tank.supply_obs
		WHERE ts < CASE kind WHEN 'EXCHANGE_INVENTORY' THEN @old::timestamptz ELSE @week::timestamptz END)
	OR EXISTS (SELECT 1 FROM tank.capture_targets WHERE expires_at < @old::timestamptz)`

	keptDaysSQL = `SELECT max(checked_at) > now() - toIntervalHour(1) AS fresh, toString(count()) AS days,
	toString(max(checked_at)) AS refreshed_at FROM mkt.preserved_days`

	keepDays       = 90
	keepSupplyDays = 7
	lateDays       = 2
)

type numbers struct {
	Researched, Alerts, NotSent      int64
	LongestWait                      float64
	HotTokens, Queued, Running       int64
	Lag                              float64
	FailedCards                      int64
	FilterCalls, TokensIn, TokensOut int64
}

func (n *Notices) heartbeat(ctx context.Context, now time.Time) error {
	now = now.UTC()
	if n.chat == 0 || now.Hour() < n.hour || (now.Hour() == n.hour && now.Minute() < n.minute) {
		return nil
	}
	key := rows.TelegramKeyHeartbeat(now)
	sent, err := telegramdb.ByKey(ctx, n.store, key)
	if err != nil || sent != nil {
		return err
	}
	found, _, err := store.One[numbers](ctx, n.store, numbersSQL, pgx.NamedArgs{"now": now, "news": rows.NewsPriority})
	if err != nil {
		return err
	}
	if n.items != nil {
		found.Running += int64(n.items.Running())
	}
	failing, err := n.failingFeeds(ctx)
	if err != nil {
		return err
	}
	text := found.text(n.diskLabel(), n.cleanupProblems(ctx, now), failing)
	return n.store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		return n.send(ctx, tx, contracts.OutMessage{Key: key, Content: rows.NoticeContent{Text: text}})
	})
}

func (f numbers) text(disk string, problems, failing []string) string {
	text := fmt.Sprintf("Tank 24h: researched=%d; alerts sent=%d; not sent=%d; longest wait=%dm; hot tokens=%d; "+
		"queue lag=%ss; analysis backlog queued=%d, running=%d; filter calls=%d, tokens=%d/%d; %s",
		f.Researched, f.Alerts, f.NotSent, int64(f.LongestWait/60), f.HotTokens, strconv.FormatFloat(f.Lag, 'f', 0, 64), f.Queued, f.Running,
		f.FilterCalls, f.TokensIn, f.TokensOut, disk)
	if f.FailedCards > 0 {
		text += fmt.Sprintf("; Ops: не удалось доставить или обновить %d карточек", f.FailedCards)
	}
	for _, problem := range problems {
		text += "; " + problem
	}
	if len(failing) > 0 {
		text += "; failing source feeds: " + strings.Join(failing, ", ")
	}
	return text
}

func (n *Notices) diskLabel() string {
	usage, err := n.disk(n.dataDir)
	if err != nil {
		n.log.Error("The free space of the data disk could not be read", "error", fault.KindOf(err))
		return "data disk free space unknown"
	}
	label := fmt.Sprintf("data disk free %.1f of %.1f GiB", float64(usage.free)/gib, float64(usage.total)/gib)
	if float64(usage.free) < n.lowDisk*gib {
		return "LOW DISK SPACE: " + label
	}
	return label
}

func (n *Notices) cleanupProblems(ctx context.Context, now time.Time) []string {
	var problems []string
	overdue, err := n.overdue(ctx, now)
	switch {
	case err != nil:
		n.log.Error("The age of the kept rows could not be read", "error", fault.KindOf(err))
		problems = append(problems, "PostgreSQL cleanup check failed")
	case overdue:
		problems = append(problems, "PostgreSQL cleanup overdue")
	}
	if !n.checkDeletes {
		return problems
	}
	fresh, refreshed, err := n.keptDays(ctx)
	switch {
	case err != nil:
		n.log.Error("The ClickHouse list of kept days could not be read", "error", fault.KindOf(err))
		problems = append(problems, "ClickHouse deletion check failed")
	case !fresh:
		problems = append(problems, "ClickHouse deletion stopped, list of kept days last refreshed: "+refreshed)
	}
	return problems
}

func (n *Notices) overdue(ctx context.Context, now time.Time) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, n.checkTimeout)
	defer cancel()
	found, _, err := store.One[bool](ctx, n.store, overdueSQL, pgx.NamedArgs{
		"old": now.AddDate(0, 0, -keepDays-lateDays), "week": now.AddDate(0, 0, -keepSupplyDays-lateDays),
	})
	return found, err
}

func (n *Notices) keptDays(ctx context.Context) (fresh bool, refreshed string, err error) {
	ctx, cancel := context.WithTimeout(ctx, n.checkTimeout)
	defer cancel()
	found, err := n.market.Rows(ctx, keptDaysSQL, nil)
	if err != nil {
		return false, "", err
	}
	if len(found) != 1 {
		return false, "", fault.Runtime("ClickHouse returned %d rows instead of one", len(found))
	}
	if record.Str(found[0], "days") == "0" {
		return false, "never", nil
	}
	return record.Truthy(found[0]["fresh"]), record.Str(found[0], "refreshed_at") + " UTC", nil
}

func (n *Notices) failingFeeds(ctx context.Context) ([]string, error) {
	stored, err := newsdb.Feeds(ctx, n.store)
	return n.failing(stored), err
}

func (n *Notices) failing(stored []rows.Feed) []string {
	reads := map[feed][]bool{}
	for _, row := range stored {
		reads[feed{source: row.SourceID, key: row.Feed}] = row.RecentReads
	}
	var failing []string
	for _, f := range n.feeds {
		recent, failed := reads[feed{source: f.source, key: f.key}], 0
		for _, ok := range recent {
			if !ok {
				failed++
			}
		}
		if len(recent) > 0 && float64(failed)/float64(len(recent)) >= n.readAlarm {
			failing = append(failing, fmt.Sprintf("%s %d/%d", f.label, failed, len(recent)))
		}
	}
	return failing
}

func (n *Notices) readSources(gen *config.Generation) error {
	document, err := gen.YAML("sources")
	if err != nil {
		return err
	}
	for _, value := range record.List(document, "sources") {
		source, _ := value.(record.Record)
		id := record.Str(source, "source_id")
		n.names[id] = record.Str(source, "name")
		for index, value := range record.List(source, "feeds") {
			entry, _ := value.(record.Record)
			key, err := newsdb.FeedKey(entry)
			if err != nil {
				return err
			}
			n.feeds = append(n.feeds, feed{source: id, key: key, label: fmt.Sprintf("%s:%d", id, index)})
		}
	}
	return nil
}
