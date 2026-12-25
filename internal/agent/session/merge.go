package session

import (
	"context"
	"slices"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
)

const mergePriority = 1

func (s *Service) Merge(ctx context.Context, tx store.Tx, survivorID, absorbedID string, readings []string) error {
	if _, err := eventsdb.Lock(ctx, tx, survivorID, absorbedID); err != nil {
		return err
	}
	var ids []string
	absorbed := ""
	for _, eventID := range []string{survivorID, absorbedID} {
		open, err := agentdb.OpenFor(ctx, tx, eventID)
		if err != nil {
			return err
		}
		if open == nil {
			continue
		}
		ids = append(ids, open.SessionID)
		if eventID == absorbedID {
			absorbed = open.SessionID
		}
	}
	locked, err := agentdb.LockSessions(ctx, tx, ids...)
	if err != nil {
		return err
	}
	target, err := s.openFor(ctx, tx, survivorID)
	if err != nil {
		return err
	}
	var dropped *rows.ResearchPayload
	if absorbed != "" {
		if dropped, err = s.unreportedResearch(ctx, tx, absorbed, absorbedID); err != nil {
			return err
		}
	}
	if absorbed != "" && locked[absorbed].Status == rows.SessionOpen {
		if err := s.move(ctx, tx, absorbed, target, agentdb.MoveMerge); err != nil {
			return err
		}
	}
	items, err := readingItems(ctx, tx, survivorID, readings)
	if err != nil {
		return err
	}
	key := contracts.KeyMerge(absorbedID)
	added, err := s.add(ctx, tx, target, key, mergePriority, rows.MergePayload{
		Kind: string(contracts.ItemAdded), EventID: survivorID, AbsorbedEventID: absorbedID,
		ItemIDs: items, ReadingIDs: append([]string{}, readings...),
	})
	if err != nil {
		return err
	}
	if !added {
		s.Log.Warn("The session already has this input", "session_id", target.SessionID, "key", key)
	}
	if dropped != nil {
		if err := s.inheritResearch(ctx, tx, target, survivorID, *dropped); err != nil {
			return err
		}
	}
	return s.OpsCards.Merged(ctx, tx, survivorID, target.SessionID, absorbed)
}

func readingItems(ctx context.Context, tx store.Tx, eventID string, readings []string) ([]string, error) {
	items := []string{}
	if len(readings) == 0 {
		return items, nil
	}
	snapshot, err := eventsdb.Load(ctx, tx, eventID)
	if err != nil {
		return nil, err
	}
	for _, readingID := range readings {
		at := slices.IndexFunc(snapshot.Readings, func(r rows.Reading) bool { return r.ReadingID == readingID })
		if at < 0 {
			return nil, fault.Key(readingID)
		}
		if item := snapshot.Readings[at].ItemID; !slices.Contains(items, item) {
			items = append(items, item)
		}
	}
	return items, nil
}
