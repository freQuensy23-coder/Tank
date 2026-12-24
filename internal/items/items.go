package items

import (
	"context"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type Query struct {
	Text      string
	SourceIDs []string
	Since     *time.Time
	Limit     int
}

type SamePublication func(a, b rows.Item) bool

func ID(sourceID, externalID string) string                     { panic("not implemented") }
func ExternalID(raw string) string                              { panic("not implemented") }
func View(item rows.Item) record.Record                         { panic("not implemented") }
func ClipHits(views []record.Record, limit int) []record.Record { panic("not implemented") }
func SearchQuery(text string) (tsquery string, ok bool)         { panic("not implemented") }
func Search(ctx context.Context, q store.Querier, s Query) ([]rows.Item, error) {
	panic("not implemented")
}
func LockContents(ctx context.Context, tx store.Tx, contentHashes []string) error {
	panic("not implemented")
}
func FindOriginal(ctx context.Context, tx store.Tx, item rows.Item, same SamePublication) (itemID string, found bool, err error) {
	panic("not implemented")
}
