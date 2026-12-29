package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const ReplacedNotice = "The sandbox of this session was replaced with a fresh one after a sandbox environment update. " +
	"Files under /workspace and elsewhere in the sandbox, installed packages, running processes and the browser " +
	"profile from earlier turns are gone; files in /mnt/session/outputs and memory stores under /mnt/memory are kept, " +
	"and this conversation and its history are intact. Recreate anything from the old sandbox that you still need."

const movedNotice = "The model was unavailable for a while. That time does not count for this turn, so its times moved: " +
	"turn.started_at is now %s and turn.ends_at is now %s; turn.publish_by, if the turn has one, moved by the same time."

var (
	errTurnLimit = errors.New("the turn reached its time limit")
	errTurnYield = errors.New("the turn gave way to a more urgent input of its session")
)

func (s *Service) turn(ctx context.Context, j *job) error {
	session, err := agentdb.Session(ctx, s.Store, j.sessionID)
	if err != nil || session == nil || session.Status != rows.SessionOpen {
		return err
	}
	j.attempts = session.TurnAttempts
	started := session.TurnStartedAt != nil
	active, err := s.activeInput(ctx, *session)
	if err != nil {
		return err
	}
	if active == nil {
		return s.forgetAttempt(ctx, *session)
	}
	box, err := s.openBox(ctx, *session, *active)
	if err != nil {
		return err
	}
	prompt, err := s.Prompts.Build(ctx)
	if err != nil {
		return err
	}
	if started {
		session, err = s.refresh(ctx, *session, prompt, box)
	} else {
		session, active, err = s.take(ctx, *session, *active, prompt, box)
	}
	if err != nil || session == nil {
		return err
	}
	j.attempts = session.TurnAttempts
	given := contracts.Turn{
		Session: *session, Input: active.row, Kind: active.trigger(), ItemID: active.lastItem(), Prompt: prompt, Box: box,
	}
	if given.Kind == contracts.Research {
		given.Effort = s.agent.ResearchEffort
	}
	var notices []string
	if started && box.Replaced() {
		notices = append(notices, ReplacedNotice)
	}
	if moved := s.moved(*session, *active); moved != "" {
		notices = append(notices, moved)
	}
	given.Notice = strings.Join(notices, "\n\n")
	text, err := s.run(ctx, given, *active)
	yielded := errors.Is(err, errTurnYield)
	if yielded || errors.Is(err, errTurnLimit) {
		s.Log.Warn("A background turn was ended early",
			"session_id", session.SessionID, "kind", string(given.Kind), "reason", err.Error())
		text, err = "", nil
	}
	if err != nil {
		return err
	}
	return s.finish(ctx, session.SessionID, *active, text, yielded)
}

func (s *Service) moved(session rows.Session, active input) string {
	var told rows.InputContent
	if !contracts.Background(active.Kind) || json.Unmarshal(active.row.Content, &told) != nil || told.Text == nil {
		return ""
	}
	began := timeprec.ISO(*session.TurnStartedAt)
	if strings.Contains(*told.Text, began) {
		return ""
	}
	return fmt.Sprintf(movedNotice, began, timeprec.ISO(session.TurnStartedAt.Add(s.limit(active))))
}

func (s *Service) activeInput(ctx context.Context, session rows.Session) (*input, error) {
	if session.TurnStartedAt == nil {
		waiting, err := agentdb.Waiting(ctx, s.Store, session.SessionID)
		if err != nil || len(waiting) == 0 {
			return nil, err
		}
		return known(readInput(waiting[0]))
	}
	read, err := readInputs(ctx, s.Store, session.SessionID)
	if err != nil {
		return nil, err
	}
	if len(read) == 0 {
		return nil, fault.Runtime("Agent session %s runs a turn without an input", session.SessionID)
	}
	return known(read[len(read)-1])
}

func known(in input) (*input, error) {
	if in.Kind == "" {
		return nil, fault.Value("Input %d of agent session %s has no kind", in.row.ID, in.row.SessionID)
	}
	return &in, nil
}

func (s *Service) openBox(ctx context.Context, session rows.Session, active input) (contracts.Box, error) {
	var files contracts.SessionFiles
	var err error
	if s.sheets {
		if files.Sheets, err = s.TokenSheets.Files(ctx, s.Store, session.SheetRevisions); err != nil {
			return nil, err
		}
	}
	if active.Kind == contracts.UserQuestion {
		if files.Attachments, err = s.Answers.Attachments(ctx, active.QuestionID); err != nil {
			return nil, err
		}
	}
	box, err := s.Sandbox.Open(ctx, session.SessionID, files)
	if err != nil && ctx.Err() == nil && (exhausted(err) || s.Sandbox.Ready(ctx) != nil) {
		return nil, &sandboxOutage{cause: err}
	}
	return box, err
}

func (s *Service) message(ctx context.Context, session rows.Session, active input, box contracts.Box) (text string, err error) {
	if active.Kind == contracts.UserQuestion {
		text, err = s.Answers.Message(ctx, active.QuestionID)
	} else {
		text, err = s.Prompts.Message(ctx, s.Store, session, active.Kind, active.raw)
	}
	if err == nil && box.Replaced() {
		text = ReplacedNotice + "\n\n" + text
	}
	return text, err
}

func (s *Service) take(
	ctx context.Context, session rows.Session, active input, prompt contracts.PromptBundle, box contracts.Box,
) (*rows.Session, *input, error) {
	now := s.Clock.Now()
	session.TurnStartedAt = &now
	text, err := s.message(ctx, session, active, box)
	if err != nil {
		return nil, nil, err
	}
	content, err := json.Marshal(rows.InputContent{Payload: active.raw, Text: &text})
	if err != nil {
		return nil, nil, err
	}
	var taken *rows.Session
	err = s.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		taken = nil
		current, err := lockOpen(ctx, tx, session.SessionID)
		if err != nil || current == nil || current.TurnStartedAt != nil {
			return err
		}
		row, err := agentdb.Take(ctx, tx, active.row.ID, content)
		if err != nil || row == nil {
			return err
		}
		current.TurnStartedAt, current.LastInputAt = &now, later(current.LastInputAt, now)
		current.TurnAttempts, current.NextTurnAt = 0, nil
		s.describe(current, prompt, box)
		if err := agentdb.SaveSession(ctx, tx, *current); err != nil {
			return err
		}
		active.row, taken = *row, current
		return s.OpsCards.Session(ctx, tx, session.SessionID)
	})
	return taken, &active, err
}

func (s *Service) refresh(
	ctx context.Context, session rows.Session, prompt contracts.PromptBundle, box contracts.Box,
) (current *rows.Session, err error) {
	if !s.describe(&session, prompt, box) && session.NextTurnAt == nil {
		return &session, nil
	}
	err = s.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if current, err = lockOpen(ctx, tx, session.SessionID); err != nil || current == nil {
			return err
		}
		if current.TurnStartedAt == nil {
			current = nil
			return nil
		}
		s.describe(current, prompt, box)
		current.NextTurnAt = nil
		return agentdb.SaveSession(ctx, tx, *current)
	})
	return current, err
}

func (s *Service) describe(session *rows.Session, prompt contracts.PromptBundle, box contracts.Box) (changed bool) {
	spec := box.Spec()
	changed = session.Model != s.agent.ModelID || session.PromptVersion != prompt.Version ||
		session.SandboxSpec == nil || *session.SandboxSpec != spec
	session.Model, session.PromptVersion, session.SandboxSpec = s.agent.ModelID, prompt.Version, &spec
	return changed
}

func (s *Service) run(ctx context.Context, turn contracts.Turn, active input) (string, error) {
	sessionID := turn.Session.SessionID
	s.mu.Lock()
	s.boxes[sessionID] = turn.Box
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.boxes, sessionID)
		s.mu.Unlock()
		if err := turn.Box.CloseBrowser(ctx); err != nil && ctx.Err() == nil {
			s.Log.Warn("The browser of a session was not closed", "session_id", sessionID, "error", fault.KindOf(err))
		}
	}()
	bounded, stop := s.bounded(ctx, turn, active)
	defer stop()
	text, err := s.TurnRunner.Run(bounded, turn)
	if _, found := modelOutage(err); found {
		return "", err
	}
	if cause := context.Cause(bounded); err != nil && ctx.Err() == nil &&
		(errors.Is(cause, errTurnLimit) || errors.Is(cause, errTurnYield)) {
		return "", cause
	}
	return text, err
}

func (s *Service) bounded(ctx context.Context, turn contracts.Turn, active input) (context.Context, func()) {
	started := turn.Session.TurnStartedAt
	if !contracts.Background(turn.Kind) || started == nil {
		return ctx, func() {}
	}
	limit, below, sessionID := s.limit(active), interruptedBelow(active), turn.Session.SessionID
	bounded, cancel := context.WithCancelCause(ctx)
	var watching sync.WaitGroup
	watching.Go(func() {
		for {
			wait := pollEvery
			if limit > 0 {
				left := limit - s.Clock.Now().Sub(*started)
				if left <= 0 {
					cancel(errTurnLimit)
					return
				}
				wait = min(left, pollEvery)
			}
			if urgent, err := agentdb.UrgentWaiting(bounded, s.Store, sessionID, below); err == nil && urgent {
				cancel(errTurnYield)
				return
			}
			if s.Clock.Sleep(bounded, wait) != nil {
				return
			}
		}
	})
	return bounded, func() {
		cancel(nil)
		watching.Wait()
	}
}

func (s *Service) forgetAttempt(ctx context.Context, session rows.Session) error {
	if session.TurnAttempts == 0 {
		return nil
	}
	return s.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		current, err := lockOpen(ctx, tx, session.SessionID)
		if err != nil || current == nil || current.TurnStartedAt != nil {
			return err
		}
		current.TurnAttempts, current.NextTurnAt = 0, nil
		return agentdb.SaveSession(ctx, tx, *current)
	})
}

func lockOpen(ctx context.Context, tx store.Tx, sessionID string) (*rows.Session, error) {
	locked, err := agentdb.LockSessions(ctx, tx, sessionID)
	if err != nil {
		return nil, err
	}
	session, found := locked[sessionID]
	if !found || session.Status != rows.SessionOpen {
		return nil, nil
	}
	return &session, nil
}
