package session

import (
	"context"
	"log/slog"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/workloop"
)

const (
	GoneText   = "Продолжить нельзя: сессии агента для этого сообщения больше нет."
	FailedText = "Агент не ответил: ход сессии завершился ошибкой. Сессия сохранена, вопрос можно задать ещё раз."
	EmptyText  = "Агент завершил ход без текстового ответа."

	closedText = "Продолжить нельзя: сессия агента по этому сообщению закрыта после "

	sessionsFolder   = "agent-sessions"
	pollEvery        = 5 * time.Second
	defaultKeepDays  = 7
	defaultReminders = 20

	defaultResearchMinutes = 30
	defaultWakeMinutes     = 10
)

type Deps struct {
	Store       *store.Store
	Gen         *config.Generation
	Clock       clock.Clock
	IDs         clock.IDGen
	Log         *slog.Logger
	Lost        <-chan struct{}
	Prompts     contracts.Prompts
	TurnRunner  contracts.TurnRunner
	Sandbox     contracts.Sandbox
	TokenSheets contracts.TokenSheets
	Answers     contracts.Answers
	Files       contracts.Files
	OpsCards    contracts.OpsCards
	Notices     contracts.Notices
}

type Service struct {
	Deps
	agent     config.AgentSettings
	folder    string
	keepDays  float64
	reminders int
	limits    map[contracts.InputKind]time.Duration
	replay    bool
	sheets    bool
	loop      *workloop.Loop[string, *job]

	mu      sync.Mutex
	last    string
	boxes   map[string]contracts.Box
	stopped chan struct{}

	sweeping  sync.Mutex
	nextSweep time.Time
}

var (
	_ contracts.Sessions = (*Service)(nil)
	_ contracts.ToolSet  = (*Service)(nil)
)

func New(d Deps) (*Service, error) {
	agent, err := d.Gen.Agent()
	if err != nil {
		return nil, err
	}
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	d.Log = d.Log.With(redact.LoggerKey, "tank.sessions")
	settings := d.Gen.Settings()
	s := &Service{
		Deps: d, agent: agent, replay: settings.Replay,
		folder:    filepath.Join(settings.DataDir, sessionsFolder),
		sheets:    settings.TokenContextEnabled && !settings.Replay,
		keepDays:  d.Gen.ThresholdFloat("session_keep_days", defaultKeepDays),
		reminders: d.Gen.ThresholdInt("agent_completion_reminders_per_session", defaultReminders),
		limits: map[contracts.InputKind]time.Duration{
			contracts.Research:     minutes(d.Gen.ThresholdFloat("research_turn_limit_min", defaultResearchMinutes)),
			contracts.ScheduleWake: minutes(d.Gen.ThresholdFloat("wake_turn_limit_min", defaultWakeMinutes)),
		},
		boxes: map[string]contracts.Box{},
		loop: &workloop.Loop[string, *job]{
			Name: "sessions", Slots: agent.MaxRunning, Poll: pollEvery, Clock: d.Clock, Log: d.Log, Lost: d.Lost,
		},
	}
	if s.replay {
		s.keepDays, s.reminders = 0, 0
	}
	return s, nil
}

func minutes(n float64) time.Duration { return time.Duration(n * float64(time.Minute)) }

func (s *Service) Session(ctx context.Context, q store.Querier, sessionID string) (*rows.Session, error) {
	return agentdb.Session(ctx, q, sessionID)
}

func (s *Service) Folder(sessionID string) string { return filepath.Join(s.folder, sessionID) }

func (s *Service) Wake() { s.loop.Wake() }

func (s *Service) Running() int { return len(s.loop.Busy()) }

func (s *Service) Run(ctx context.Context) error {
	stopped := make(chan struct{})
	s.mu.Lock()
	s.stopped = stopped
	s.mu.Unlock()
	defer close(stopped)
	return s.loop.Run(ctx, source{s})
}

func (s *Service) Drain(ctx context.Context) error {
	s.loop.Drain()
	s.mu.Lock()
	stopped := s.stopped
	s.mu.Unlock()
	if stopped == nil {
		return nil
	}
	select {
	case <-stopped:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func ClosedText(days int) string {
	word := "дней"
	if days%10 == 1 && days%100 != 11 {
		word = "дня"
	}
	return closedText + strconv.Itoa(days) + " " + word + " без сообщений."
}
