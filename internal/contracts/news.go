package contracts

import (
	"context"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type CardSource struct {
	ItemID, SourceID, Class, URL, Author string
}

type CardNews struct {
	What, Why, NotConfirmed, Lead string
	KnownBefore, Verified         bool
	Link                          rows.EvidenceLink
	Source                        CardSource
	At                            time.Time
	Precision                     rows.Precision
	OldSince                      *time.Time
}

type CardVerdict struct {
	Published bool
	Reason    string
	Version   int32
	NotBefore time.Time
}

type NewsCards interface {
	Announce(ctx context.Context, tx store.Tx, call ToolCall, news CardNews) (CardVerdict, error)
	ShownClass(ctx context.Context, q store.Querier, eventID string) (*rows.EventClass, error)
}
