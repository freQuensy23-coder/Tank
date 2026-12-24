package newsdb

import (
	"context"
	"encoding/json"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type Stage int

const (
	StageFetch Stage = iota
	StageFilter
	StageRoute
)

type PollResult struct {
	SourceID, Feed string
	Now            time.Time
	OK             bool
	Cursor         json.RawMessage
	ReportedErrors map[string]string
	LastError      *string
	NotBefore      *time.Time
}

type Score struct {
	Relevance           *float64
	Calls               int16
	TokensIn, TokensOut int32
	Now                 time.Time
}

func LockFeed(ctx context.Context, tx store.Tx, sourceID, feed string) (*rows.Feed, error) {
	panic("not implemented")
}
func Feeds(ctx context.Context, q store.Querier) ([]rows.Feed, error) { panic("not implemented") }
func FeedKey(entry record.Record) (string, error)                     { panic("not implemented") }
func FinishPoll(ctx context.Context, tx store.Tx, r PollResult) error { panic("not implemented") }
func RaiseFast(ctx context.Context, tx store.Tx, sourceIDs []string, until time.Time) error {
	panic("not implemented")
}

func Get(ctx context.Context, q store.Querier, itemID string) (*rows.Item, error) {
	panic("not implemented")
}
func Known(ctx context.Context, q store.Querier, sourceID string, externalIDs []string) (map[string]string, error) {
	panic("not implemented")
}
func Insert(ctx context.Context, tx store.Tx, item rows.Item) (inserted bool, err error) {
	panic("not implemented")
}
func Due(ctx context.Context, q store.Querier, stage Stage, now time.Time, busy []string, n int) ([]rows.Item, error) {
	panic("not implemented")
}
func SetText(ctx context.Context, tx store.Tx, item rows.Item, now time.Time) (changed bool, err error) {
	panic("not implemented")
}
func SetDuplicate(ctx context.Context, tx store.Tx, itemID, originalID string) (changed bool, err error) {
	panic("not implemented")
}
func AddScore(ctx context.Context, q store.Querier, itemID string, s Score) error {
	panic("not implemented")
}
func FilterOut(ctx context.Context, tx store.Tx, itemID string) (changed bool, err error) {
	panic("not implemented")
}
func GiveToAgent(ctx context.Context, tx store.Tx, itemID, sessionID string, r rows.Route) (changed bool, err error) {
	panic("not implemented")
}
func Finish(ctx context.Context, tx store.Tx, itemID string, to rows.ItemStatus, outcome string) (changed bool, err error) {
	panic("not implemented")
}
func SetOutcome(ctx context.Context, tx store.Tx, itemID, outcome string) (changed bool, err error) {
	panic("not implemented")
}
func ClearOutcome(ctx context.Context, tx store.Tx, itemIDs []string) error { panic("not implemented") }
func Recapture(ctx context.Context, tx store.Tx, itemID string, now time.Time) (changed bool, err error) {
	panic("not implemented")
}
func Reopen(ctx context.Context, tx store.Tx, itemID string, analysis int, now time.Time) (changed bool, err error) {
	panic("not implemented")
}
func Later(ctx context.Context, q store.Querier, itemID string, at time.Time) error {
	panic("not implemented")
}
func Fail(ctx context.Context, tx store.Tx, itemID, class string, stage Stage, retryAfter time.Duration, now time.Time) (status rows.ItemStatus, err error) {
	panic("not implemented")
}
func SessionItems(ctx context.Context, q store.Querier, sessionID string, status rows.ItemStatus) ([]rows.Item, error) {
	panic("not implemented")
}
func MoveToSession(ctx context.Context, tx store.Tx, itemIDs []string, sessionID string) error {
	panic("not implemented")
}
func BackToNew(ctx context.Context, tx store.Tx, itemIDs []string, now time.Time) error {
	panic("not implemented")
}
