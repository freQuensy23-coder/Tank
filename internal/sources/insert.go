package sources

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/items"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type merged struct{ externalID, original string }

type stored struct {
	inserted   int
	duplicates []merged
	shown      []string
}

func (n *stored) add(more stored) {
	n.inserted += more.inserted
	n.duplicates = append(n.duplicates, more.duplicates...)
}

func (s *Service) prepare(f *feed, found []entry, first bool) ([]rows.Item, []contracts.EntryError) {
	var ready []rows.Item
	var refused []contracts.EntryError
	seen := map[string]bool{}
	for i, e := range found {
		if f.source.id == filingSource && !s.filings.Matches(e.row) {
			continue
		}
		e.old = e.old || first
		item, err := s.item(f, e)
		if err != nil {
			refused = append(refused, refusedEntry(e, i, err))
			continue
		}
		if seen[item.ExternalID] {
			continue
		}
		seen[item.ExternalID] = true
		item.Status = rows.ItemNew
		if e.old {
			item.Status = rows.ItemBaseline
		}
		ready = append(ready, item)
	}
	return ready, refused
}

func externalIDs(ready []rows.Item) []string {
	ids := make([]string, len(ready))
	for i, item := range ready {
		ids[i] = item.ExternalID
	}
	return ids
}

func (s *Service) insert(ctx context.Context, tx store.Tx, f *feed, ready []rows.Item) (stored, error) {
	var done stored
	if len(ready) == 0 {
		return done, nil
	}
	diffs := f.source.id == instrumentSource
	if diffs {
		var err error
		if ready, err = repeated(ctx, tx, ready); err != nil {
			return done, err
		}
	}
	known, err := newsdb.Known(ctx, tx, f.source.id, externalIDs(ready))
	if err != nil {
		return done, err
	}
	fresh := slices.DeleteFunc(slices.Clone(ready), func(item rows.Item) bool {
		_, ok := known[item.ExternalID]
		return ok
	})
	var hashes []string
	for _, item := range fresh {
		if item.ContentHash != nil {
			hashes = append(hashes, *item.ContentHash)
		}
	}
	if err := items.LockContents(ctx, tx, hashes); err != nil {
		return done, err
	}
	now := s.Clock.Now()
	for _, item := range slices.Backward(fresh) {
		item.NextAttemptAt = now
		if item.Status == rows.ItemNew && item.ContentHash != nil {
			var original string
			var found bool
			if !diffs {
				if original, found, err = items.FindOriginal(ctx, tx, item, s.SourceParser.SamePublication); err != nil {
					return done, err
				}
			}
			if found {
				item.Status, item.DuplicateOf = rows.ItemDuplicate, &original
			} else {
				item.Relevance = s.relevance(item)
			}
		}
		inserted, err := newsdb.Insert(ctx, tx, item)
		if err != nil {
			return done, err
		}
		if !inserted {
			continue
		}
		done.inserted++
		switch {
		case item.Status == rows.ItemDuplicate:
			done.duplicates = append(done.duplicates, merged{item.ExternalID, *item.DuplicateOf})
		case item.Status == rows.ItemNew && item.ContentHash != nil:
			done.shown = append(done.shown, item.ItemID)
		}
	}
	return done, nil
}

func repeated(ctx context.Context, tx store.Tx, ready []rows.Item) ([]rows.Item, error) {
	type occurrence struct {
		ExternalID string
		ObservedAt time.Time
	}
	stored, err := store.Collect[occurrence](ctx, tx, `SELECT external_id, observed_at FROM tank.items
		WHERE source_id = @source AND external_id = ANY(@ids::text[])`,
		pgx.NamedArgs{"source": instrumentSource, "ids": externalIDs(ready)})
	if err != nil {
		return nil, err
	}
	first := make(map[string]time.Time, len(stored))
	for _, one := range stored {
		first[one.ExternalID] = one.ObservedAt
	}
	ready = slices.Clone(ready)
	for i, item := range ready {
		at, known := first[item.ExternalID]
		if !known || at.Equal(item.ObservedAt.Truncate(time.Microsecond)) {
			continue
		}
		ready[i].ExternalID = items.ExternalID(item.ExternalID + "|" + timeprec.ISO(item.ObservedAt))
		ready[i].ItemID = items.ID(item.SourceID, ready[i].ExternalID)
	}
	return ready, nil
}

func (s *Service) show(ctx context.Context, tx store.Tx, itemIDs []string) error {
	if len(itemIDs) == 0 {
		return nil
	}
	return s.OpsCards.Items(ctx, tx, itemIDs...)
}

func (s *Service) relevance(item rows.Item) *float64 {
	subtype, _ := item.Meta["subtype"].(string)
	role, _ := item.Meta["author_role"].(string)
	if s.SourcePolicy.IsFiltered(item.SourceID, subtype, role) {
		return nil
	}
	always := 1.0
	return &always
}

func (s *Service) insertPage(ctx context.Context, f *feed, ready []rows.Item) (stored, error) {
	var done stored
	if len(ready) == 0 {
		return done, nil
	}
	known, err := newsdb.Known(ctx, s.Store, f.source.id, externalIDs(ready))
	if err != nil || len(known) == len(ready) {
		return done, err
	}
	err = s.settled(ctx, func(ctx context.Context) error {
		return s.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) (err error) {
			if done, err = s.insert(ctx, tx, f, ready); err != nil {
				return err
			}
			return s.show(ctx, tx, done.shown)
		})
	})
	if err == nil {
		s.committed(f, done)
	}
	return done, err
}

func (s *Service) committed(f *feed, done stored) {
	for _, one := range done.duplicates {
		s.Log.Warn("source entry merged as a duplicate", "feed", f.label(), "entry", one.externalID, "item", one.original)
	}
	if done.inserted == 0 {
		return
	}
	s.articles.Wake()
	if s.Wake != nil {
		s.Wake()
	}
}
