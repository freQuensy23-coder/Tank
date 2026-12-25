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
	if in.Priority >= contracts.BackgroundPriority && !s.background() {
		return contracts.Posted{Skipped: true}, nil
	}
	target, _, err := s.address(ctx, tx, in.To)
	if err != nil {
		return contracts.Posted{}, err
	}
	if in.IfIdle {
		busy, err := s.occupied(ctx, tx, target)
		if err != nil || busy {
			return contracts.Posted{SessionID: target.SessionID, Skipped: busy}, err
		}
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

func (s *Service) background() bool { return !s.replay && s.loop.Slots > 1 }

func (s *Service) occupied(ctx context.Context, tx store.Tx, session rows.Session) (bool, error) {
	if session.TurnStartedAt != nil || session.TurnAttempts > 0 {
		return true, nil
	}
	waiting, err := agentdb.Waiting(ctx, tx, session.SessionID)
	return len(waiting) > 0, err
}

func (s *Service) PostItem(
	ctx context.Context, tx store.Tx, to contracts.Address, item rows.Item, kind contracts.InputKind, priority int16,
) (contracts.Posted, error) {
	var posted contracts.Posted
	err := tx.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		target, eventID, err := s.address(ctx, tx, to)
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
		content := rows.ItemPayload{Kind: string(kind), ItemID: item.ItemID}
		if kind == contracts.ItemAdded {
			content.EventID = eventID
		}
		if stored.Route != nil {
			content.ReanalysisAttempt = stored.Route.Reanalysis
		}
		route := rows.Route{}
		if item.Route != nil {
			route = *item.Route
		}
		given, err := newsdb.GiveToAgent(ctx, tx, item.ItemID, target.SessionID, route)
		if err != nil {
			return err
		}
		if !given {
			return errSettled
		}
		analysis, err := agentdb.AnalysisNumber(ctx, tx, target.SessionID, item.ItemID)
		if err != nil {
			return err
		}
		added, err := s.add(ctx, tx, target, contracts.KeyItem(item.ItemID, analysis), priority, content)
		if err != nil {
			return err
		}
		if !added {
			return fault.Runtime("Agent session %s already has item %s", target.SessionID, item.ItemID)
		}
		return s.OpsCards.Items(ctx, tx, item.ItemID)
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

func (s *Service) EnsureOpen(ctx context.Context, tx store.Tx, eventID string) (string, error) {
	target, _, err := s.address(ctx, tx, contracts.Address{EventID: eventID})
	return target.SessionID, err
}

func (s *Service) BindEvent(ctx context.Context, tx store.Tx, sessionID, eventID string) error {
	locked, err := agentdb.LockSessions(ctx, tx, sessionID)
	if err != nil {
		return err
	}
	session, found := locked[sessionID]
	switch {
	case !found:
		return fault.Key(sessionID)
	case session.EventID != nil && *session.EventID == eventID:
		return nil
	case session.EventID != nil:
		return fault.Value("Agent session %s already has event %s", sessionID, *session.EventID)
	case session.Status != rows.SessionOpen:
		return fault.Value("Agent session %s is not open", sessionID)
	}
	session.EventID = &eventID
	return agentdb.SaveSession(ctx, tx, session)
}

func (s *Service) address(ctx context.Context, tx store.Tx, to contracts.Address) (target rows.Session, eventID string, err error) {
	switch {
	case to.Question:
		target, err = s.forQuestion(ctx, tx, to.SessionID)
		return target, "", err
	case to.NewSubject:
		target, err = s.create(ctx, tx, nil)
		return target, "", err
	case to.EventID != "":
		event, err := lockEvents(ctx, tx, to.EventID)
		if err != nil {
			return target, "", err
		}
		target, err = s.openFor(ctx, tx, event)
		return target, event, err
	case to.SessionID != "":
		return s.forSession(ctx, tx, to.SessionID)
	}
	return target, "", fault.Value("The input has no address")
}

func (s *Service) forSession(ctx context.Context, tx store.Tx, sessionID string) (target rows.Session, eventID string, err error) {
	known, err := agentdb.Session(ctx, tx, sessionID)
	if err != nil {
		return target, "", err
	}
	if known == nil {
		return target, "", fault.Key(sessionID)
	}
	if known.EventID != nil {
		if eventID, err = lockEvents(ctx, tx, *known.EventID); err != nil {
			return target, "", err
		}
	}
	locked, err := agentdb.LockSessions(ctx, tx, sessionID)
	if err != nil {
		return target, "", err
	}
	if target = locked[sessionID]; target.Status == rows.SessionOpen {
		return target, eventID, nil
	}
	if eventID == "" {
		return target, "", fault.Value("Agent session %s is not open", sessionID)
	}
	target, err = s.openFor(ctx, tx, eventID)
	return target, eventID, err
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
	if known.EventID == nil && asked.EventID != nil {
		return none, errMoved
	}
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

func openSessions(ctx context.Context, tx store.Tx, eventID *string) ([]rows.Session, error) {
	if eventID == nil {
		return nil, nil
	}
	survivor, err := lockEvents(ctx, tx, *eventID)
	if err != nil {
		return nil, err
	}
	events := []string{survivor}
	if survivor != *eventID {
		events = append(events, *eventID)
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
		return s.create(ctx, tx, &eventID)
	}
	locked, err := agentdb.LockSessions(ctx, tx, open.SessionID)
	if err != nil {
		return rows.Session{}, err
	}
	if session := locked[open.SessionID]; session.Status == rows.SessionOpen {
		return session, nil
	}
	return s.create(ctx, tx, &eventID)
}

func (s *Service) create(ctx context.Context, tx store.Tx, eventID *string) (rows.Session, error) {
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
