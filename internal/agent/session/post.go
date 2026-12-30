package session

import (
	"context"
	"errors"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

var (
	errMoved   = errors.New("the row changed while its lock was awaited")
	errSettled = errors.New("the item is not new any more")
)

func (s *Service) Post(ctx context.Context, tx store.Tx, in contracts.Input) (contracts.Posted, error) {
	target, err := s.address(ctx, tx, in.To)
	if err != nil {
		return contracts.Posted{}, err
	}
	added, err := s.add(ctx, tx, target, in.Key, in.Priority, in.Payload)
	if err != nil {
		return contracts.Posted{}, err
	}
	if !added {
		s.Log.Warn("The session already has this input", "session_id", target.SessionID, "key", in.Key)
	}
	return contracts.Posted{SessionID: target.SessionID, Duplicate: !added}, nil
}

func (s *Service) PostItem(
	ctx context.Context, tx store.Tx, eventID string, item rows.Item, kind contracts.InputKind,
) (contracts.Posted, error) {
	var posted contracts.Posted
	err := tx.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		target, err := s.address(ctx, tx, contracts.Address{EventID: eventID})
		if err != nil {
			return err
		}
		stored, err := newsdb.Get(ctx, tx, item.ItemID)
		if err != nil {
			return err
		}
		if stored == nil {
			return fault.Key(item.ItemID)
		}
		posted.SessionID = target.SessionID
		route := rows.Route{}
		if item.Route != nil {
			route = *item.Route
		}
		given, err := newsdb.GiveToAgent(ctx, tx, item.ItemID, target.EventID, target.SessionID, route)
		if err != nil {
			return err
		}
		if !given {
			return errSettled
		}
		return s.addArticle(ctx, tx, target, *stored, kind)
	})
	if !errors.Is(err, errSettled) {
		return posted, err
	}
	stored, err := newsdb.Get(ctx, tx, item.ItemID)
	if err != nil || stored == nil {
		return contracts.Posted{Duplicate: true}, err
	}
	posted = contracts.Posted{Duplicate: true}
	if stored.SessionID != nil {
		posted.SessionID = *stored.SessionID
	}
	return posted, nil
}

func (s *Service) addArticle(
	ctx context.Context, tx store.Tx, target rows.Session, item rows.Item, kind contracts.InputKind,
) error {
	content := rows.ItemPayload{Kind: string(kind), ItemID: item.ItemID}
	if kind == contracts.ItemAdded {
		content.EventID = target.EventID
	}
	if item.Route != nil {
		content.ReanalysisAttempt = item.Route.Reanalysis
	}
	analysis, err := agentdb.AnalysisNumber(ctx, tx, target.SessionID, item.ItemID)
	if err != nil {
		return err
	}
	added, err := s.add(ctx, tx, target, contracts.KeyItem(item.ItemID, analysis), item.Priority+1, content)
	if err != nil {
		return err
	}
	if !added {
		return fault.Runtime("Agent session %s already has item %s", target.SessionID, item.ItemID)
	}
	return s.OpsCards.Items(ctx, tx, item.ItemID)
}

func (s *Service) EnsureOpen(ctx context.Context, tx store.Tx, eventID string) (string, error) {
	target, err := s.address(ctx, tx, contracts.Address{EventID: eventID})
	return target.SessionID, err
}

func (s *Service) address(ctx context.Context, tx store.Tx, to contracts.Address) (rows.Session, error) {
	if to.Question {
		return s.forQuestion(ctx, tx, to.SessionID)
	}
	if to.EventID == "" {
		return rows.Session{}, fault.Value("The input has no address")
	}
	event, err := lockEvents(ctx, tx, to.EventID)
	if err != nil {
		return rows.Session{}, err
	}
	return s.openFor(ctx, tx, event)
}

func (s *Service) forQuestion(ctx context.Context, tx store.Tx, sessionID string) (target rows.Session, err error) {
	err = repeat(ctx, tx, func(ctx context.Context, tx store.Tx) error {
		target, err = s.questionTarget(ctx, tx, sessionID)
		return err
	})
	return target, err
}

func repeat(ctx context.Context, tx store.Tx, fn func(ctx context.Context, tx store.Tx) error) error {
	for {
		if err := tx.InTx(ctx, fn); !errors.Is(err, errMoved) {
			return err
		}
	}
}

func (s *Service) questionTarget(ctx context.Context, tx store.Tx, sessionID string) (rows.Session, error) {
	none := rows.Session{}
	known, err := agentdb.Session(ctx, tx, sessionID)
	if err != nil {
		return none, err
	}
	if known == nil || s.replay {
		return none, &contracts.PostRefused{Text: GoneText}
	}
	successors, err := openSessions(ctx, tx, known.EventID)
	if err != nil {
		return none, err
	}
	ids := []string{sessionID}
	for _, successor := range successors {
		ids = append(ids, successor.SessionID)
	}
	locked, err := agentdb.LockSessions(ctx, tx, ids...)
	if err != nil {
		return none, err
	}
	asked := locked[sessionID]
	switch asked.Status {
	case rows.SessionOpen:
		return asked, nil
	case rows.SessionClosed:
		return none, &contracts.PostRefused{Text: ClosedText(int(s.keepDays))}
	}
	if len(successors) > 0 {
		current := locked[successors[0].SessionID]
		if current.Status != rows.SessionOpen {
			return none, errMoved
		}
		return current, nil
	}
	asked.Status, asked.StatusReason, asked.ClosedAt = rows.SessionOpen, nil, nil
	return asked, nil
}

func openSessions(ctx context.Context, tx store.Tx, eventID string) ([]rows.Session, error) {
	survivor, err := lockEvents(ctx, tx, eventID)
	if err != nil {
		return nil, err
	}
	events := []string{survivor}
	if survivor != eventID {
		events = append(events, eventID)
	}
	var open []rows.Session
	for _, event := range events {
		found, err := agentdb.OpenFor(ctx, tx, event)
		if err != nil {
			return nil, err
		}
		if found != nil {
			open = append(open, *found)
		}
	}
	return open, nil
}

func lockEvents(ctx context.Context, tx store.Tx, eventID string) (survivor string, err error) {
	err = repeat(ctx, tx, func(ctx context.Context, tx store.Tx) error {
		chain, err := mergeChain(ctx, tx, eventID)
		if err != nil {
			return err
		}
		locked, err := eventsdb.Lock(ctx, tx, chain...)
		if err != nil {
			return err
		}
		survivor = chain[len(chain)-1]
		if locked[survivor].MergedInto != nil {
			return errMoved
		}
		return nil
	})
	return survivor, err
}

func mergeChain(ctx context.Context, tx store.Tx, eventID string) ([]string, error) {
	chain := []string{eventID}
	for {
		event, err := eventsdb.Get(ctx, tx, chain[len(chain)-1])
		if err != nil {
			return nil, err
		}
		if event == nil {
			return nil, fault.Key(chain[len(chain)-1])
		}
		if event.MergedInto == nil {
			return chain, nil
		}
		chain = append(chain, *event.MergedInto)
	}
}

func (s *Service) openFor(ctx context.Context, tx store.Tx, eventID string) (rows.Session, error) {
	open, err := agentdb.OpenFor(ctx, tx, eventID)
	if err != nil {
		return rows.Session{}, err
	}
	if open == nil {
		return s.create(ctx, tx, eventID)
	}
	locked, err := agentdb.LockSessions(ctx, tx, open.SessionID)
	if err != nil {
		return rows.Session{}, err
	}
	if session := locked[open.SessionID]; session.Status == rows.SessionOpen {
		return session, nil
	}
	return s.create(ctx, tx, eventID)
}

func (s *Service) create(ctx context.Context, tx store.Tx, eventID string) (rows.Session, error) {
	now := s.Clock.Now()
	session := rows.Session{
		SessionID: s.IDs.NewID(rows.PrefixSession), EventID: eventID, Status: rows.SessionOpen,
		OpenedAt: now, LastInputAt: now, SheetRevisions: map[string]int32{},
		Model: s.agent.ModelID, PromptVersion: s.agent.PromptVersion,
	}
	if s.sheets {
		revisions, err := s.TokenSheets.Revisions(ctx, tx)
		if err != nil {
			return session, err
		}
		if revisions != nil {
			session.SheetRevisions = revisions
		}
	}
	return session, agentdb.AddSession(ctx, tx, session)
}

func (s *Service) add(
	ctx context.Context, tx store.Tx, session rows.Session, key string, priority int16, value any,
) (added bool, err error) {
	content, err := inputContent(value, nil)
	if err != nil {
		return false, err
	}
	now := s.Clock.Now()
	added, err = agentdb.AddInput(ctx, tx, rows.Message{
		SessionID: session.SessionID, Kind: rows.MessageInput, DedupKey: &key, Priority: priority,
		Content: content, CreatedAt: now,
	})
	if err != nil || !added {
		return added, err
	}
	session.LastInputAt = later(session.LastInputAt, now)
	if err := agentdb.SaveSession(ctx, tx, session); err != nil {
		return false, err
	}
	tx.AfterCommit(func(context.Context) { s.Wake() })
	return true, nil
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
