package session

import (
	"context"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

func (s *Service) HandOver(ctx context.Context, tx store.Tx, itemID, fromEventID, toEventID string, whole bool) error {
	if _, err := eventsdb.Lock(ctx, tx, fromEventID, toEventID); err != nil {
		return err
	}
	from, err := agentdb.OpenFor(ctx, tx, fromEventID)
	if err != nil {
		return err
	}
	to, err := agentdb.OpenFor(ctx, tx, toEventID)
	if err != nil {
		return err
	}
	var ids []string
	for _, open := range []*rows.Session{from, to} {
		if open != nil {
			ids = append(ids, open.SessionID)
		}
	}
	locked, err := agentdb.LockSessions(ctx, tx, ids...)
	if err != nil {
		return err
	}
	target, err := s.openFor(ctx, tx, toEventID)
	if err != nil {
		return err
	}
	if whole && from != nil && locked[from.SessionID].Status == rows.SessionOpen {
		if err := s.move(ctx, tx, from.SessionID, target, agentdb.MoveMerge); err != nil {
			return err
		}
	}
	if err := newsdb.MoveItem(ctx, tx, []string{itemID}, toEventID, target.SessionID); err != nil {
		return err
	}
	item, err := newsdb.Get(ctx, tx, itemID)
	if err != nil {
		return err
	}
	if item == nil {
		return fault.Key(itemID)
	}
	if err := eventsdb.FreshNews(ctx, tx, toEventID, s.Clock.Now()); err != nil {
		return err
	}
	return s.addArticle(ctx, tx, target, *item, contracts.ItemAdded)
}

func (s *Service) move(ctx context.Context, tx store.Tx, from string, to rows.Session, why agentdb.MoveReason) error {
	moved, err := agentdb.MoveWaiting(ctx, tx, from, to.SessionID, why)
	if err != nil {
		return err
	}
	var continued []string
	for _, m := range moved {
		if in := readInput(m); in.Kind == contracts.Continue && in.ItemID != "" {
			continued = append(continued, in.ItemID)
		}
	}
	if err := newsdb.MoveItem(ctx, tx, continued, to.EventID, to.SessionID); err != nil {
		return err
	}
	to.LastInputAt = later(to.LastInputAt, s.Clock.Now())
	if err := agentdb.SaveSession(ctx, tx, to); err != nil {
		return err
	}
	tx.AfterCommit(func(context.Context) { s.Wake() })
	return nil
}
