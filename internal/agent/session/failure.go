package session

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

const moveQuestionsSQL = `UPDATE tank.telegram_messages SET session_id = @to
WHERE id = ANY(@ids::bigint[]) AND direction = 'IN'`

func (s *Service) fail(ctx context.Context, j *job, class string, final bool) error {
	return s.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		return repeat(ctx, tx, func(ctx context.Context, tx store.Tx) error {
			return s.failOnce(ctx, tx, j, class, final)
		})
	})
}

func (s *Service) failOnce(ctx context.Context, tx store.Tx, j *job, class string, final bool) error {
	known, err := agentdb.Session(ctx, tx, j.sessionID)
	if err != nil || known == nil {
		return err
	}
	final = final || j.attempts > 0
	survivor, ids := "", []string{j.sessionID}
	if final && known.EventID != nil {
		if survivor, err = lockEvents(ctx, tx, *known.EventID); err != nil {
			return err
		}
		open, err := agentdb.OpenFor(ctx, tx, survivor)
		if err != nil {
			return err
		}
		if open != nil {
			ids = append(ids, open.SessionID)
		}
	}
	locked, err := agentdb.LockSessions(ctx, tx, ids...)
	if err != nil {
		return err
	}
	session := locked[j.sessionID]
	if session.Status != rows.SessionOpen || session.TurnAttempts != j.attempts {
		return nil
	}
	if !final {
		return s.firstFailure(ctx, tx, session)
	}
	if about(session) != about(*known) {
		return errMoved
	}
	return s.lastFailure(ctx, tx, session, survivor, class)
}

func (s *Service) lastFailure(ctx context.Context, tx store.Tx, session rows.Session, survivor, class string) error {
	active, err := s.failedInput(ctx, tx, session)
	if err != nil {
		return err
	}
	if kept, err := s.keepResearch(ctx, tx, session, active, class); kept || err != nil {
		return err
	}
	now := s.Clock.Now()
	endTurn(&session)
	session.Status, session.StatusReason, session.ClosedAt = rows.SessionFailed, &class, &now
	if err := agentdb.SaveSession(ctx, tx, session); err != nil {
		return err
	}
	touched := []string{session.SessionID}
	unanswered := []input{active}
	target, questions := "", []int64{}
	if survivor != "" {
		if target, questions, err = s.handOver(ctx, tx, session.SessionID, survivor); err != nil {
			return err
		}
		if target != "" {
			touched = append(touched, target)
		}
	} else {
		dropped, err := s.release(ctx, tx, session.SessionID)
		if err != nil {
			return err
		}
		unanswered = append(unanswered, dropped...)
	}
	if err := s.failItems(ctx, tx, session.SessionID, active); err != nil {
		return err
	}
	if len(questions) > 0 {
		if _, err := store.Affected(ctx, tx, moveQuestionsSQL, pgx.NamedArgs{"to": target, "ids": questions}); err != nil {
			return err
		}
	}
	for _, in := range unanswered {
		if in.Kind == contracts.UserQuestion {
			if err := s.Answers.Record(ctx, tx, in.QuestionID, FailedText, false); err != nil {
				return err
			}
		}
	}
	switch active.Kind {
	case contracts.ConditionFired, contracts.Milestone, contracts.CallExpired, contracts.Research, contracts.ScheduleWake:
		if err := s.Notices.InputFailed(ctx, tx, session.SessionID, active.Kind, class); err != nil {
			return err
		}
	}
	for _, sessionID := range touched {
		if err := s.OpsCards.Session(ctx, tx, sessionID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) failedInput(ctx context.Context, tx store.Tx, session rows.Session) (input, error) {
	if session.TurnStartedAt != nil {
		read, err := readInputs(ctx, tx, session.SessionID)
		if err != nil || len(read) == 0 {
			return input{}, err
		}
		return read[len(read)-1], nil
	}
	waiting, err := agentdb.Waiting(ctx, tx, session.SessionID)
	if err != nil || len(waiting) == 0 {
		return input{}, err
	}
	first := readInput(waiting[0])
	content := waiting[0].Content
	if first.raw != nil {
		if content, err = json.Marshal(rows.InputContent{Payload: first.raw}); err != nil {
			return input{}, err
		}
	}
	taken, err := agentdb.Take(ctx, tx, first.row.ID, content)
	if err != nil || taken == nil {
		return input{}, err
	}
	first.row = *taken
	return first, nil
}

func (s *Service) handOver(
	ctx context.Context, tx store.Tx, from, eventID string,
) (target string, questions []int64, err error) {
	waiting, err := agentdb.Waiting(ctx, tx, from)
	if err != nil {
		return "", nil, err
	}
	moves := false
	for _, m := range waiting {
		if strings.HasPrefix(*m.DedupKey, reminderPrefix) {
			continue
		}
		moves = true
		if in := readInput(m); in.Kind == contracts.UserQuestion {
			questions = append(questions, in.QuestionID)
		}
	}
	if !moves {
		_, err := agentdb.DropWaiting(ctx, tx, from)
		return "", nil, err
	}
	to, err := s.openFor(ctx, tx, eventID)
	if err != nil {
		return "", nil, err
	}
	return to.SessionID, questions, s.move(ctx, tx, from, to, agentdb.MoveFailure)
}

func (s *Service) move(ctx context.Context, tx store.Tx, from string, to rows.Session, why agentdb.MoveReason) error {
	if _, err := agentdb.MoveWaiting(ctx, tx, from, to.SessionID, why); err != nil {
		return err
	}
	to.LastInputAt = later(to.LastInputAt, s.Clock.Now())
	if err := agentdb.SaveSession(ctx, tx, to); err != nil {
		return err
	}
	tx.AfterCommit(func(context.Context) { s.Wake() })
	return nil
}

func (s *Service) release(ctx context.Context, tx store.Tx, sessionID string) ([]input, error) {
	dropped, err := agentdb.DropWaiting(ctx, tx, sessionID)
	if err != nil {
		return nil, err
	}
	var items []string
	inputs := make([]input, len(dropped))
	for i, m := range dropped {
		inputs[i] = readInput(m)
		if inputs[i].Kind != contracts.CompletionReminder {
			items = append(items, inputs[i].items()...)
		}
	}
	return inputs, s.routeAgain(ctx, tx, items)
}

func (s *Service) routeAgain(ctx context.Context, tx store.Tx, items []string) error {
	if len(items) == 0 {
		return nil
	}
	if err := newsdb.BackToNew(ctx, tx, items, s.Clock.Now()); err != nil {
		return err
	}
	return s.OpsCards.Items(ctx, tx, items...)
}

func (s *Service) failItems(ctx context.Context, tx store.Tx, sessionID string, active input) error {
	left, err := newsdb.SessionItems(ctx, tx, sessionID, rows.ItemWithAgent)
	if err != nil {
		return err
	}
	for _, item := range left {
		if _, err := newsdb.Finish(ctx, tx, item.ItemID, rows.ItemFailed, newsdb.OutcomeSessionFailed); err != nil {
			return err
		}
	}
	for _, item := range active.items() {
		if _, err := newsdb.SetOutcome(ctx, tx, item, newsdb.OutcomeSessionFailed); err != nil {
			return err
		}
	}
	return nil
}
