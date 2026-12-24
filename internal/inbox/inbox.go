package inbox

import (
	"log/slog"
	"path/filepath"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

const (
	sessionsFolder = "agent-sessions"
	uploadsFolder  = "uploads"
	outboxFolder   = "outbox"
	mountedUploads = "/workspace/uploads"

	fileWait = 60 * time.Second
)

type Deps struct {
	Store               *store.Store
	Gen                 *config.Generation
	Clock               clock.Clock
	Log                 *slog.Logger
	Outbox              contracts.Outbox
	Client              contracts.TelegramClient
	AlertsChat, OpsChat int64
}

type Service struct {
	Deps
	folder string
	wait   time.Duration
}

var (
	_ contracts.Answers = (*Service)(nil)
	_ contracts.Files   = (*Service)(nil)
)

func New(d Deps) (*Service, error) {
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	d.Log = d.Log.With(redact.LoggerKey, "tank.inbox")
	data, err := filepath.Abs(d.Gen.Settings().DataDir)
	if err != nil {
		return nil, err
	}
	return &Service{Deps: d, folder: filepath.Join(data, sessionsFolder), wait: fileWait}, nil
}

func (s *Service) isOps(chat int64) bool {
	return s.OpsChat != 0 && chat == s.OpsChat && chat != s.AlertsChat
}

func (s *Service) isOurs(chat int64) bool {
	return s.AlertsChat != 0 && chat == s.AlertsChat || s.isOps(chat)
}
