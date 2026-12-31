package eventsdb

import (
	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type Snapshot struct {
	Event      rows.Event
	Articles   []rows.Item
	Decisions  []StoryDecision
	Milestones []rows.Milestone
}

var (
	ErrNotFound = fault.Value("The row does not exist")
	ErrMerged   = fault.Value("The event is merged into another event")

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
			if x == nil {
				continue
			}
			texts := make([]string, len(x))
			for i, text := range x {
				texts[i] = store.CleanText(text)
			}
			args[name] = texts
		}
	}
	return args
}
