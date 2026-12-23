package queue

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	slowClaim      = 500 * time.Millisecond
	lateDelivery   = time.Second
	deferralRepeat = 60 * time.Second
)

type deferral struct {
	at      time.Duration
	count   int64
	reasons string
}

func (q *Queue) Claim(ctx context.Context) (job Job, ok bool, err error) {
	started := q.clock.Mono()
	err = q.store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		job, ok, err = q.claim(ctx, tx)
		return err
	})
	if err != nil {
		return Job{}, false, err
	}
	q.logClaim(q.clock.Mono()-started, job, ok)
	return job, ok, nil
}

func (q *Queue) claim(ctx context.Context, tx store.Tx) (Job, bool, error) {
	var held []string
	if err := scanOne(ctx, tx, heldSQL, []any{cappedKinds()}, &held); err != nil {
		return Job{}, false, err
	}
	var document []byte
	var busy, fresh bool
	var deferred int64
	if err := scanOne(ctx, tx, claimSQL, []any{claimArguments(held)}, &document, &busy, &fresh, &deferred); err != nil {
		return Job{}, false, err
	}
	if deferred > 0 {
		q.logDeferral(deferred, busy, fresh)
	}
	if document == nil {
		return Job{}, false, nil
	}
	doc, err := record.DecodeRecord(document)
	return Job{Doc: doc}, err == nil, err
}

func scanOne(ctx context.Context, tx store.Tx, sql string, args []any, into ...any) error {
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := rows.Scan(into...); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (q *Queue) logClaim(elapsed time.Duration, job Job, ok bool) {
	kind, note, late := "None", "no DELIVER", time.Duration(0)
	if ok {
		kind = string(job.Kind())
		if due, timed := job.RunAfter(); timed && job.Kind() == Deliver && job.Attempts() == 1 {
			late = q.clock.Now().Sub(due)
			note = fmt.Sprintf("first claimed %.2f s after run_after", late.Seconds())
		}
	}
	if elapsed > slowClaim || late > lateDelivery {
		q.log.Info(fmt.Sprintf("claim_job %.2f s, type %s, %s", elapsed.Seconds(), kind, note))
	}
}

func (q *Queue) logDeferral(count int64, busy, fresh bool) {
	var parts []string
	if busy {
		parts = append(parts, "analysis job running or due")
	}
	if fresh {
		parts = append(parts, "event without FULL card")
	}
	reasons, now := strings.Join(parts, ", "), q.clock.Mono()
	q.mu.Lock()
	defer q.mu.Unlock()
	if last := q.deferral; last != nil && last.count == count && last.reasons == reasons && now-last.at < deferralRepeat {
		return
	}
	q.deferral = &deferral{at: now, count: count, reasons: reasons}
	q.log.Info(fmt.Sprintf("deferring %d due REACTION_CAPTURE behind event analysis: %s", count, reasons))
}

func (q *Queue) RecoverAll(ctx context.Context) (int64, error) {
	return q.store.Exec(ctx, recoverSQL)
}
