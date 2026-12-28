package session

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
)

const (
	defaultResearchMinutes      = 30
	defaultResearchTotalMinutes = 45
	defaultFinalMinutes         = 5
	defaultNewsInterruptions    = 2

	pauseAfterResearch = 5 * time.Minute
)

type researchRules struct {
	turn, total, final float64
	interruptions      int
}

func readResearchRules(gen *config.Generation) researchRules {
	return researchRules{
		turn:          gen.ThresholdFloat("research_turn_limit_min", defaultResearchMinutes),
		total:         gen.ThresholdFloat("research_total_limit_min", defaultResearchTotalMinutes),
		final:         gen.ThresholdFloat("research_final_turn_min", defaultFinalMinutes),
		interruptions: gen.ThresholdInt("research_news_interruptions", defaultNewsInterruptions),
	}
}

func (r researchRules) next(done rows.ResearchPayload, spent float64, yielded, byReader bool) *rows.ResearchPayload {
	next := done
	next.Resumed = true
	next.SpentMinutes += spent
	if done.Final {
		next.TurnMinutes = r.final - next.SpentMinutes
		if !yielded || next.TurnMinutes <= 0 {
			return nil
		}
		return &next
	}
	left := r.total - next.SpentMinutes
	if !yielded || left <= r.final {
		next.Final, next.Undisturbed, next.SpentMinutes, next.TurnMinutes = true, true, 0, r.final
		return &next
	}
	if !byReader {
		next.Interruptions++
	}
	next.Undisturbed = next.Interruptions >= r.interruptions
	next.TurnMinutes = min(r.turn, left)
	return &next
}

func (s *Service) limit(active input) time.Duration {
	if active.Kind == contracts.Research && active.TurnMinutes > 0 {
		return minutes(active.TurnMinutes)
	}
	return s.limits[active.Kind]
}

func interruptedBelow(active input) int16 {
	if active.Undisturbed {
		return contracts.QuestionPriority + 1
	}
	return contracts.BackgroundPriority
}

func reportDue(ctx context.Context, tx store.Tx, active input) (done rows.ResearchPayload, due bool, err error) {
	if err := json.Unmarshal(active.raw, &done); err != nil {
		return done, false, err
	}
	event, err := eventsdb.Get(ctx, tx, done.EventID)
	if err != nil || event == nil || event.MergedInto != nil {
		return done, false, err
	}
	report, err := telegramdb.ByKey(ctx, tx, rows.TelegramKeyReport(done.EventID, 0))
	return done, err == nil && report == nil, err
}

func (s *Service) keepResearch(
	ctx context.Context, tx store.Tx, session rows.Session, active input, class string,
) (kept bool, err error) {
	if active.Kind != contracts.Research {
		return false, nil
	}
	done, due, err := reportDue(ctx, tx, active)
	if err != nil || !due || done.Final {
		return false, err
	}
	s.Log.Warn("A research failed twice; its final turn follows",
		"session_id", session.SessionID, "event_id", done.EventID, "class", class)
	later := s.Clock.Now().Add(pauseAfterResearch)
	endTurn(&session)
	session.NextTurnAt = &later
	if err := agentdb.SaveSession(ctx, tx, session); err != nil {
		return false, err
	}
	if err := s.addResearch(ctx, tx, session, active, *s.research.next(done, 0, false, false)); err != nil {
		return false, err
	}
	return true, s.OpsCards.Session(ctx, tx, session.SessionID)
}

func (s *Service) addResearch(
	ctx context.Context, tx store.Tx, session rows.Session, after input, next rows.ResearchPayload,
) error {
	key := contracts.KeyResearchResumed(next.EventID, after.row.ID)
	added, err := s.add(ctx, tx, session, key, contracts.ResearchPriority, next)
	if err == nil && !added {
		s.Log.Warn("The continuation of a research was not added", "session_id", session.SessionID, "key", key)
	}
	return err
}

func (s *Service) continueResearch(
	ctx context.Context, tx store.Tx, session *rows.Session, active input, started time.Time, yielded bool,
) error {
	done, due, err := reportDue(ctx, tx, active)
	if err != nil || !due {
		return err
	}
	waiting, err := agentdb.Waiting(ctx, tx, session.SessionID)
	if err != nil {
		return err
	}
	byReader := len(waiting) > 0 && waiting[0].Priority <= contracts.QuestionPriority
	next := s.research.next(done, (s.Clock.Now().Sub(started) - active.idle).Minutes(), yielded, byReader)
	if next == nil {
		s.Log.Warn("A research ended without its report", "session_id", session.SessionID, "event_id", done.EventID)
		return nil
	}
	return s.addResearch(ctx, tx, *session, active, *next)
}

func (s *Service) unreportedResearch(ctx context.Context, tx store.Tx, sessionID, eventID string) (*rows.ResearchPayload, error) {
	report, err := telegramdb.ByKey(ctx, tx, rows.TelegramKeyReport(eventID, 0))
	if err != nil || report != nil {
		return nil, err
	}
	session, err := agentdb.Session(ctx, tx, sessionID)
	if err != nil || session == nil {
		return nil, err
	}
	pending, err := agentdb.Waiting(ctx, tx, sessionID)
	if err != nil {
		return nil, err
	}
	inputs := make([]input, len(pending))
	for i, m := range pending {
		inputs[i] = readInput(m)
	}
	if session.TurnStartedAt != nil {
		read, err := readInputs(ctx, tx, sessionID)
		if err != nil {
			return nil, err
		}
		if len(read) > 0 {
			inputs = append(inputs, read[len(read)-1])
		}
	}
	for _, in := range inputs {
		if in.Kind == contracts.Research && in.row.DedupKey != nil &&
			strings.HasPrefix(*in.row.DedupKey, contracts.KeyResearch(eventID)) {
			var research rows.ResearchPayload
			return &research, json.Unmarshal(in.raw, &research)
		}
	}
	return nil, nil
}

func (s *Service) inheritResearch(
	ctx context.Context, tx store.Tx, target rows.Session, survivorID string, dropped rows.ResearchPayload,
) error {
	if !s.background() {
		return nil
	}
	had, err := agentdb.HasInput(ctx, tx, contracts.KeyResearch(survivorID))
	if err != nil || had {
		return err
	}
	report, err := telegramdb.ByKey(ctx, tx, rows.TelegramKeyReport(survivorID, 0))
	if err != nil || report != nil {
		return err
	}
	_, err = s.add(ctx, tx, target, contracts.KeyResearch(survivorID), contracts.ResearchPriority, rows.ResearchPayload{
		Kind: string(contracts.Research), EventID: survivorID, CardKind: dropped.CardKind, CardSentAt: dropped.CardSentAt,
	})
	return err
}
