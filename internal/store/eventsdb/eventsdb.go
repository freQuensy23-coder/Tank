package eventsdb

import (
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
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

var (
	ErrNotFound     = fault.Value("The row does not exist")
	ErrMerged       = fault.Value("The event is merged into another event")
	ErrMergeBlocked = fault.Value("The event has an open call or a card waiting to be sent")

	errMergedMeanwhile = fault.Value("The event was merged while its lock was awaited")
)

func missing(table, id string) error {
	return fault.Wrap(fault.ValueError, ErrNotFound, "Missing %s: %s", table, id)
}

func cleaned(args pgx.NamedArgs) pgx.NamedArgs {
	for name, value := range args {
		switch x := value.(type) {
		case string:
			args[name] = store.CleanText(x)
		case *string:
			if x != nil {
				args[name] = store.CleanText(*x)
			}
		case []string:
			texts := make([]string, len(x))
			for i, text := range x {
				texts[i] = store.CleanText(text)
			}
			args[name] = texts
		}
	}
	return args
}
