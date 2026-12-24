package market

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/redact"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/capturedb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
	"github.com/freQuensy23-coder/Tank/internal/workloop"
)

const (
	pollInterval   = 250 * time.Millisecond
	stepTime       = 20 * time.Second
	waitsKept      = 24 * time.Hour
	defaultHotCap  = 15
	notRequested   = "NOT_REQUESTED"
	waitExpired    = "BOUNDED_PREREQUISITE_WAIT_EXPIRED"
	backfillOpened = "PRE_EVENT_CAPTURE_PENDING"
	incomplete     = "INCOMPLETE"
)

var classPriority = map[rows.EventClass]int16{
	rows.ClassLow: 1, rows.ClassMaterial: 2, rows.ClassMajor: 3, rows.ClassShock: 4,
}

type Deps struct {
	Store      *store.Store
	ClickHouse *clickhouse.Client
	Gen        *config.Generation
	Clock      clock.Clock
	Log        *slog.Logger
	Capture    contracts.Capture
}

type waitKey struct {
	eventID, tokenID string
	anchor           int64
}

type waited struct {
	at     time.Time
	result record.Record
}

type Service struct {
	store    *store.Store
	series   *clickhouse.Client
	gen      *config.Generation
	clock    clock.Clock
	log      *slog.Logger
	capture  contracts.Capture
	registry *registry
	replay   bool
	counts   dayCounts

	mu    sync.Mutex
	waits map[waitKey]waited
}

var _ contracts.Market = (*Service)(nil)

func New(d Deps) (*Service, error) {
	if d.Store == nil || d.ClickHouse == nil || d.Gen == nil || d.Clock == nil || d.Log == nil || d.Capture == nil {
		return nil, errors.New("market: the store, ClickHouse, the configuration, the clock, the log and the capture client are required")
	}
	registry, err := loadRegistry(d.Gen)
	if err != nil {
		return nil, err
	}
	return &Service{
		store: d.Store, series: d.ClickHouse, gen: d.Gen, clock: d.Clock, log: d.Log.With(redact.LoggerKey, "tank.market.service"),
		capture: d.Capture, registry: registry, replay: d.Gen.Settings().Replay, waits: map[waitKey]waited{},
	}, nil
}

func (s *Service) Escalate(ctx context.Context, eventID string, tokens []contracts.TokenPriority, anchor contracts.Anchor, now time.Time) error {
	if len(tokens) == 0 {
		return fault.Value("ESCALATE_TOKENS requires tokens")
	}
	for _, token := range tokens {
		if _, known := s.registry.byToken[token.TokenID]; !known {
			return fault.Value("unknown token %s", token.TokenID)
		}
	}
	return s.store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if err := capturedb.LockHotSet(ctx, tx); err != nil {
			return err
		}
		locked, err := eventsdb.Lock(ctx, tx, eventID)
		if err != nil {
			return err
		}
		event, found := locked[eventID]
		if !found {
			return fmt.Errorf("event %s: %w", eventID, eventsdb.ErrNotFound)
		}
		for _, token := range tokens {
			target := rows.Target{EventID: eventID, TokenID: token.TokenID, Priority: token.Priority, Anchor: anchor.At}
			if target.Priority == 0 {
				target.Priority = priorityOf(event)
			}
			if err := capturedb.SaveTarget(ctx, tx, target, now); err != nil {
				return err
			}
		}
		return s.settleOrders(ctx, tx, now)
	})
}

func priorityOf(event rows.Event) int16 {
	if event.Class == nil {
		return 1
	}
	return max(1, classPriority[*event.Class])
}

func (s *Service) settleOrders(ctx context.Context, tx store.Tx, now time.Time) error {
	if _, err := capturedb.RefreshExpiry(ctx, tx, now); err != nil {
		return err
	}
	_, err := capturedb.ApplyCap(ctx, tx, s.gen.ThresholdInt("hot_token_cap", defaultHotCap), now)
	return err
}

func (s *Service) Steps() []workloop.Step {
	if s.replay {
		return nil
	}
	return []workloop.Step{{Name: "capture orders", Every: time.Minute, Timeout: stepTime, Run: s.refreshOrders}}
}

func (s *Service) refreshOrders(ctx context.Context, now time.Time) error {
	s.forgetOldWaits()
	return s.store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if err := capturedb.LockHotSet(ctx, tx); err != nil {
			return err
		}
		return s.settleOrders(ctx, tx, now)
	})
}

func (s *Service) Hot(ctx context.Context) (tokens int, err error) {
	hot, err := s.hotTokens(ctx)
	return len(hot), err
}

func (s *Service) hotTokens(ctx context.Context) (map[string]bool, error) {
	active, err := capturedb.Active(ctx, s.store, s.clock.Now())
	if err != nil {
		return nil, err
	}
	hot := make(map[string]bool, len(active))
	for _, target := range active {
		hot[target.TokenID] = true
	}
	return hot, nil
}

func (s *Service) Wait(ctx context.Context, eventID, tokenID string, anchor time.Time, most time.Duration) (record.Record, error) {
	started := s.clock.Mono()
	if s.replay {
		most = 0
	}
	target, err := capturedb.Target(ctx, s.store, eventID, tokenID)
	if err != nil {
		return nil, err
	}
	if target == nil || !target.Anchor.Equal(anchor) {
		return record.Record{
			"status": notRequested, "reason": "NO_DURABLE_CAPTURE_REQUEST_FOR_EXACT_ANCHOR", "anchor": timeprec.ISO(anchor),
		}, nil
	}
	for {
		elapsed := s.clock.Mono() - started
		ended := target != nil && target.Anchor.Equal(anchor) && finished(target.BackfillStatus)
		if ended || elapsed >= most {
			result := record.Record{
				"status": incomplete, "reason": waitExpired, "bounded_wait_s": elapsed.Seconds(),
				"observed_at": timeprec.ISO(s.clock.Now()), "incomplete_windows_excluded": true,
			}
			if ended {
				result["status"], result["reason"] = string(target.BackfillStatus), optional(target.BackfillReason)
			}
			s.remember(waitKey{eventID, tokenID, anchor.UnixMicro()}, result)
			return record.CloneRecord(result), nil
		}
		if err := s.clock.Sleep(ctx, min(pollInterval, most-elapsed)); err != nil {
			return nil, err
		}
		if target, err = capturedb.Target(ctx, s.store, eventID, tokenID); err != nil {
			return nil, err
		}
	}
}

func finished(status rows.BackfillStatus) bool {
	return status == rows.BackfillComplete || status == rows.BackfillPartial || status == rows.BackfillFailed
}

func optional(text *string) any {
	if text == nil {
		return nil
	}
	return *text
}

func (s *Service) remember(key waitKey, result record.Record) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.waits[key] = waited{s.clock.Now(), result}
}

func (s *Service) recalled(key waitKey) record.Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	return record.CloneRecord(s.waits[key].result)
}

func (s *Service) forgetOldWaits() {
	s.mu.Lock()
	defer s.mu.Unlock()
	oldest := s.clock.Now().Add(-waitsKept)
	for key, wait := range s.waits {
		if wait.at.Before(oldest) {
			delete(s.waits, key)
		}
	}
}

func (s *Service) Repair(ctx context.Context, tokenID string, start, end time.Time, budget time.Duration) error {
	if s.replay {
		return nil
	}
	_, err := s.capture.Repair(ctx, tokenID, start, end, budget)
	if stopped := ctx.Err(); stopped != nil {
		return stopped
	}
	if err != nil {
		reason, safe := fault.SafeText(err)
		if !safe {
			reason = fault.KindOf(err)
		}
		s.log.Warn(fmt.Sprintf("window repair for %s: %s", tokenID, reason))
	}
	return nil
}
