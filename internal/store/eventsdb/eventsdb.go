package eventsdb

import (
	"context"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type Snapshot struct {
	Event    rows.Event
	Readings []rows.Reading
	Watches  []rows.Watch
}

type Refresh struct {
	EventID, TokenID string
	Cutoff           time.Time
}

func Lock(ctx context.Context, tx store.Tx, ids ...string) (map[string]rows.Event, error) {
	panic("not implemented")
}
func LockSurvivor(ctx context.Context, tx store.Tx, eventID string) (rows.Event, error) {
	panic("not implemented")
}
func Get(ctx context.Context, q store.Querier, eventID string) (*rows.Event, error) {
	panic("not implemented")
}
func Load(ctx context.Context, q store.Querier, eventID string) (Snapshot, error) {
	panic("not implemented")
}
func Insert(ctx context.Context, tx store.Tx, e rows.Event) error { panic("not implemented") }
func Save(ctx context.Context, tx store.Tx, e rows.Event) error   { panic("not implemented") }
func AddReview(ctx context.Context, tx store.Tx, eventID string, r rows.Review) error {
	panic("not implemented")
}
func Merge(ctx context.Context, tx store.Tx, survivorID, absorbedID string) (movedReadings []string, err error) {
	panic("not implemented")
}

func AddReading(ctx context.Context, tx store.Tx, r rows.Reading) error { panic("not implemented") }
func Fact(ctx context.Context, q store.Querier, factID string) (eventID string, fact rows.Fact, found bool, err error) {
	panic("not implemented")
}

func AddAnalysis(ctx context.Context, tx store.Tx, a rows.Analysis) error { panic("not implemented") }
func Analysis(ctx context.Context, q store.Querier, analysisID string) (*rows.Analysis, error) {
	panic("not implemented")
}
func NewestAnalysis(ctx context.Context, q store.Querier, eventID, tokenID string) (*rows.Analysis, error) {
	panic("not implemented")
}
func NewestDecision(ctx context.Context, q store.Querier, eventID, tokenID string) (*rows.Analysis, error) {
	panic("not implemented")
}
func SaveDecision(ctx context.Context, tx store.Tx, analysisID, action string, decision any, now time.Time) error {
	panic("not implemented")
}
func DueRefreshes(ctx context.Context, q store.Querier, now time.Time) ([]Refresh, error) {
	panic("not implemented")
}

func AddCard(ctx context.Context, tx store.Tx, c rows.Card) error { panic("not implemented") }
func Card(ctx context.Context, q store.Querier, eventID string, version int32) (*rows.Card, error) {
	panic("not implemented")
}
func Cards(ctx context.Context, q store.Querier, eventID string) ([]rows.Card, error) {
	panic("not implemented")
}
func AddCardReview(ctx context.Context, tx store.Tx, eventID string, version int32, r rows.Review) error {
	panic("not implemented")
}

func OpenCalls(ctx context.Context, q store.Querier, eventID string) ([]rows.Call, error) {
	panic("not implemented")
}
func DueCalls(ctx context.Context, q store.Querier, openedBefore time.Time) ([]rows.Call, error) {
	panic("not implemented")
}
func UntoldExpiredCalls(ctx context.Context, q store.Querier, eventID string) ([]rows.Call, error) {
	panic("not implemented")
}
func OpenCall(ctx context.Context, tx store.Tx, c rows.Call) (opened bool, err error) {
	panic("not implemented")
}
func CloseCall(ctx context.Context, tx store.Tx, eventID, tokenID, by string, now time.Time) (closed bool, err error) {
	panic("not implemented")
}

func AddWatch(ctx context.Context, tx store.Tx, w rows.Watch) error { panic("not implemented") }
func LiveWatches(ctx context.Context, q store.Querier, kind rows.WatchKind) ([]rows.Watch, error) {
	panic("not implemented")
}
func SetWatch(ctx context.Context, tx store.Tx, watchID string, from []rows.WatchStatus, to rows.WatchStatus, now time.Time) (*rows.Watch, error) {
	panic("not implemented")
}
func Fire(ctx context.Context, tx store.Tx, watchID string, at time.Time) (*rows.Watch, error) {
	panic("not implemented")
}
func ClearWatch(ctx context.Context, tx store.Tx, watchID string) (changed bool, err error) {
	panic("not implemented")
}
func ConsumeWatches(ctx context.Context, tx store.Tx, watchIDs []string, now time.Time) error {
	panic("not implemented")
}
func UntoldMilestones(ctx context.Context, q store.Querier, eventID string) ([]rows.Watch, error) {
	panic("not implemented")
}
func FastSources(ctx context.Context, q store.Querier, now time.Time) ([]string, error) {
	panic("not implemented")
}
