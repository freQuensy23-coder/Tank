package telegramdb

import (
	"context"
	"encoding/json"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type Lane string

const (
	LaneCards Lane = "cards"
	LaneOps   Lane = "ops"
	LaneRest  Lane = "rest"
)

func Enqueue(ctx context.Context, tx store.Tx, m rows.TelegramMessage) (id int64, inserted bool, err error) {
	panic("not implemented")
}
func Receive(ctx context.Context, tx store.Tx, m rows.TelegramMessage) (id int64, inserted bool, err error) {
	panic("not implemented")
}
func Get(ctx context.Context, q store.Querier, id int64) (*rows.TelegramMessage, error) {
	panic("not implemented")
}
func ByMessage(ctx context.Context, q store.Querier, chatID, messageID int64) (*rows.TelegramMessage, error) {
	panic("not implemented")
}
func ByKey(ctx context.Context, q store.Querier, dedupKey string) (*rows.TelegramMessage, error) {
	panic("not implemented")
}
func CardMessages(ctx context.Context, q store.Querier, eventID string) ([]rows.TelegramMessage, error) {
	panic("not implemented")
}
func Due(ctx context.Context, q store.Querier, lane Lane, now time.Time) (*rows.TelegramMessage, error) {
	panic("not implemented")
}
func SetSent(ctx context.Context, tx store.Tx, id, messageID int64, sentRev int32, now time.Time) (first bool, status rows.TelegramStatus, err error) {
	panic("not implemented")
}
func SetFailed(ctx context.Context, tx store.Tx, id int64, sentRev int32, reason string, final bool, retryAfter time.Duration, now time.Time) (rows.TelegramStatus, error) {
	panic("not implemented")
}
func Supersede(ctx context.Context, tx store.Tx, eventID string, newVersion int32) ([]int32, error) {
	panic("not implemented")
}
func Hold(ctx context.Context, tx store.Tx, eventID string, until time.Time) error {
	panic("not implemented")
}
func Touch(ctx context.Context, tx store.Tx, itemIDs []string, chatID int64, delay time.Duration, now time.Time) error {
	panic("not implemented")
}
func NewIncoming(ctx context.Context, q store.Querier, now time.Time, busy []int64, n int) ([]rows.TelegramMessage, error) {
	panic("not implemented")
}
func SetIncoming(ctx context.Context, tx store.Tx, id int64, to rows.TelegramStatus, sessionID, itemID, eventID *string, reason string) (changed bool, err error) {
	panic("not implemented")
}
func RetryIncoming(ctx context.Context, q store.Querier, id int64, class string, at time.Time) (attempts int16, err error) {
	panic("not implemented")
}
func SetContent(ctx context.Context, tx store.Tx, id int64, content json.RawMessage) error {
	panic("not implemented")
}

func CurrentSheet(ctx context.Context, q store.Querier, tokenID string) (*rows.Sheet, error) {
	panic("not implemented")
}
func CurrentRevisions(ctx context.Context, q store.Querier) (map[string]int32, error) {
	panic("not implemented")
}
func SheetAt(ctx context.Context, q store.Querier, tokenID string, revision int32) (*rows.Sheet, error) {
	panic("not implemented")
}
func AddSheet(ctx context.Context, tx store.Tx, s rows.Sheet) (sheetID int64, err error) {
	panic("not implemented")
}
func DecideSheet(ctx context.Context, tx store.Tx, sheetID int64, to rows.SheetStatus, by int64, now time.Time) (*rows.Sheet, error) {
	panic("not implemented")
}
