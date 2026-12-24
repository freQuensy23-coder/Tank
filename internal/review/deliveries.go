package review

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const deliveriesSQL = `SELECT dedup_key, status, attempts, error, message_id, created_at, sent_at
FROM tank.telegram_messages WHERE dedup_key = ANY(@keys::text[])`

type delivery struct {
	DedupKey  string
	Status    string
	Attempts  int16
	Error     *string
	MessageID *int64
	CreatedAt time.Time
	SentAt    *time.Time
}

func readDeliveries(ctx context.Context, q store.Querier, keys []string) (map[string]delivery, error) {
	found, err := store.Collect[delivery](ctx, q, deliveriesSQL, pgx.NamedArgs{"keys": append([]string{}, keys...)})
	if err != nil {
		return nil, err
	}
	deliveries := make(map[string]delivery, len(found))
	for _, one := range found {
		deliveries[one.DedupKey] = one
	}
	return deliveries, nil
}

func (d delivery) attempted() bool {
	return d.Attempts > 0 || d.Status == string(rows.TelegramSent) || d.Status == string(rows.TelegramFailed)
}

func (d delivery) reached() *time.Time {
	if d.Status != string(rows.TelegramSent) {
		return nil
	}
	return d.SentAt
}

func (d delivery) document() record.Object {
	return record.Object{
		{Key: "status", Value: d.Status}, {Key: "attempts", Value: int(d.Attempts)}, {Key: "error", Value: optional(d.Error)},
		{Key: "message_id", Value: optional(d.MessageID)}, {Key: "created_at", Value: timeprec.ISO(d.CreatedAt)},
		{Key: "sent_at", Value: moment(d.SentAt)},
	}
}
