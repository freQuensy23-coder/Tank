package opsnotice

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
)

const (
	queueWait  = "QUEUE_WAIT"
	llmSilence = "LLM_SILENCE"

	stallRows = `direction = 'OUT' AND kind = 'NOTICE' AND dedup_key COLLATE "C" >= 'stall:' AND dedup_key COLLATE "C" < 'stall;'
	AND content->>'recovered_at' IS NULL`

	stallLockSQL  = `SELECT pg_advisory_xact_lock(hashtextextended('ops-notice:stall', 0))::text`
	stallOpenSQL  = `SELECT count(*) FROM tank.telegram_messages WHERE ` + stallRows
	stallCloseSQL = `UPDATE tank.telegram_messages
	SET content = content || jsonb_build_object('recovered_at', @now::timestamptz) WHERE ` + stallRows
)

func (n *Notices) stall(ctx context.Context, now time.Time) error {
	if n.chat == 0 {
		return nil
	}
	since := now.Add(-n.stallWindow())
	facts, err := agentdb.Stall(ctx, n.store, since)
	if err != nil {
		return err
	}
	reasons := stallReasons(facts, since)
	if len(reasons) == 0 {
		_, err := store.Affected(ctx, n.store, stallCloseSQL, pgx.NamedArgs{"now": now})
		return err
	}
	return n.store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if _, _, err := store.One[string](ctx, tx, stallLockSQL, nil); err != nil {
			return err
		}
		open, _, err := store.One[int64](ctx, tx, stallOpenSQL, nil)
		if err != nil || open > 0 {
			return err
		}
		return n.send(ctx, tx, contracts.OutMessage{
			Key:     rows.TelegramKeyStall(now),
			Content: rows.NoticeContent{Text: stallText(facts, reasons, n.stallLabel, now), Reasons: reasons},
		})
	})
}

func (n *Notices) stallWindow() time.Duration {
	return time.Duration(n.stallMinutes * float64(time.Minute))
}

func stallReasons(f agentdb.StallFacts, since time.Time) []string {
	var reasons []string
	if f.OldestWaiting != nil && !f.OldestWaiting.After(since) {
		reasons = append(reasons, queueWait)
	}
	if f.RunningSince != nil && !f.RunningSince.After(since) && f.ModelCallsWithin == 0 {
		reasons = append(reasons, llmSilence)
	}
	return reasons
}

func stallText(f agentdb.StallFacts, reasons []string, minutes string, now time.Time) string {
	lines := []string{"TANK OPS · Агент не разбирает очередь"}
	if f.OldestWaiting != nil {
		lines = append(lines, fmt.Sprintf("Ждут агента: %d; самое старое ждёт %d мин (с %s UTC)",
			f.Waiting, int64(now.Sub(*f.OldestWaiting)/time.Minute), f.OldestWaiting.UTC().Format("2006-01-02 15:04")))
	}
	return strings.Join(append(lines,
		fmt.Sprintf("Сессий в работе: %d", f.Running),
		fmt.Sprintf("Вызовов модели агента за %s мин: %d", minutes, f.ModelCallsWithin),
		fmt.Sprintf("Порог: %s мин (agent_stall_alarm_min); причина: %s", minutes, strings.Join(reasons, ", ")),
	), "\n")
}
