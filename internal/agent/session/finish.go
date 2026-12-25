package session

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
)

const reminderPriority = 1

func (s *Service) finish(ctx context.Context, sessionID string, active input, text string, yielded bool) error {
	if strings.TrimSpace(text) == "" {
		text = EmptyText
	}
	err := s.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		session, err := lockOpen(ctx, tx, sessionID)
		if err != nil || session == nil || session.TurnStartedAt == nil {
			return err
		}
		endTurn(session)
		session.LastInputAt = later(session.LastInputAt, s.Clock.Now())
		if yielded && active.Kind == contracts.Research {
			if err := s.resume(ctx, tx, session, active); err != nil {
				return err
			}
		}
		if err := s.remind(ctx, tx, session, active); err != nil {
			return err
		}
		if err := agentdb.SaveSession(ctx, tx, *session); err != nil {
			return err
		}
		if active.Kind == contracts.UserQuestion {
			if err := s.Answers.Record(ctx, tx, active.QuestionID, text, true); err != nil {
				return err
			}
		}
		return s.OpsCards.Session(ctx, tx, sessionID)
	})
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.last = sessionID
	return nil
}

func (s *Service) resume(ctx context.Context, tx store.Tx, session *rows.Session, active input) error {
	var research rows.ResearchPayload
	if err := json.Unmarshal(active.raw, &research); err != nil {
		return err
	}
	report, err := telegramdb.ByKey(ctx, tx, rows.TelegramKeyReport(research.EventID, 0))
	if err != nil || report != nil {
		return err
	}
	research.Resumed = true
	_, err = s.add(ctx, tx, *session, contracts.KeyResearchResumed(research.EventID, *active.row.Seq),
		contracts.ResearchPriority, research)
	return err
}

func endTurn(session *rows.Session) {
	session.TurnStartedAt, session.TurnAttempts, session.NextTurnAt = nil, 0, nil
}

func (s *Service) remind(ctx context.Context, tx store.Tx, session *rows.Session, active input) error {
	waiting, err := agentdb.Waiting(ctx, tx, session.SessionID)
	if err != nil || len(waiting) > 0 && waiting[0].Priority < contracts.BackgroundPriority {
		return err
	}
	check := review{session: *session, turnSeq: *active.row.Seq, limit: s.reminders}
	if check.inputs, err = readInputs(ctx, tx, session.SessionID); err != nil {
		return err
	}
	items, err := newsdb.SessionItems(ctx, tx, session.SessionID, rows.ItemWithAgent)
	if err != nil {
		return err
	}
	for _, item := range items {
		check.unfinished = append(check.unfinished, item.ItemID)
	}
	event, err := eventOf(ctx, tx, *session)
	if err != nil {
		return err
	}
	if event != nil && event.MergedInto != nil {
		return s.routeAgain(ctx, tx, check.unfinished)
	}
	check.unassessed = event != nil && event.Class == nil && event.Lifecycle == rows.LifecycleOpen
	decided := check.decide()
	for _, reminder := range decided.reminders {
		if err := s.addReminder(ctx, tx, session, reminder); err != nil {
			return err
		}
	}
	for _, item := range decided.exhausted {
		if _, err := newsdb.Finish(ctx, tx, item, rows.ItemFailed, newsdb.OutcomeAgentIncomplete); err != nil {
			return err
		}
	}
	if decided.unassessable != "" {
		_, err = newsdb.SetOutcome(ctx, tx, decided.unassessable, newsdb.OutcomeAssessmentIncomplete)
	}
	return err
}

func (s *Service) addReminder(ctx context.Context, tx store.Tx, session *rows.Session, reminder rows.ReminderPayload) error {
	key := contracts.KeyReminder(reminder.Reminder)
	added, err := s.add(ctx, tx, *session, key, reminderPriority, reminder)
	if err != nil {
		return err
	}
	if !added {
		return fault.Runtime("Agent session %s already has input %s", session.SessionID, key)
	}
	session.RemindersSent = int16(reminder.Reminder)
	return nil
}

func eventOf(ctx context.Context, tx store.Tx, session rows.Session) (*rows.Event, error) {
	if session.EventID == nil {
		return nil, nil
	}
	return eventsdb.Get(ctx, tx, *session.EventID)
}
