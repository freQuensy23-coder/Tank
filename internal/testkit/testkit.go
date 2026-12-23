package testkit

import (
	"context"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/queue"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type Env struct {
	Store *store.Store
	Queue *queue.Queue
	Clock *clock.Fake
	IDs   *clock.SeqIDs
	Gen   *config.Generation
	Data  string
}

func Now() time.Time
func Context(t testing.TB) context.Context
func NewEnv(t testing.TB) *Env
func Postgres(t testing.TB) *store.Store
func PostgresURL(t testing.TB) string
func AgentRoleURL(t testing.TB, s *store.Store) string
func ClickHouse(t testing.TB) *clickhouse.Client
func Generation(t testing.TB) *config.Generation
func RepoRoot(t testing.TB) string
func Eventually(t testing.TB, within time.Duration, ok func() bool)
