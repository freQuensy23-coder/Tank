package capture

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/books"
	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/capture/internal/venue"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/pyval"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store/capturedb"
)

type Series interface {
	LatestPrints(ctx context.Context, instrumentIDs []string, start time.Time) (map[string]marketdata.FlowBar, error)
	QuoteRates(ctx context.Context, instrumentIDs []string, now time.Time) (map[time.Time]string, error)
	FlowBars(ctx context.Context, instrumentID string, start, end time.Time) ([]marketdata.FlowBar, error)
	FlowBar(ctx context.Context, instrumentID string, minute time.Time) (bar marketdata.FlowBar, stored bool, err error)
	Klines(ctx context.Context, instrumentID string, start, end time.Time) ([]marketdata.Kline, error)
	EarliestReading(ctx context.Context, instrumentID string, metric marketdata.Metric, source marketdata.SourcePath, start, end time.Time) (at time.Time, stored bool, err error)
}

type Orders interface {
	Active(ctx context.Context) ([]rows.Target, error)
	DueBackfills(ctx context.Context) ([]rows.Target, error)
	ClaimBackfill(ctx context.Context, key capturedb.TargetKey) (claimed bool, err error)
	FinishBackfill(ctx context.Context, key capturedb.TargetKey, status rows.BackfillStatus, reason string) (recorded bool, err error)
}

type Writer interface {
	Sink(row marketdata.Row)
	Flush(ctx context.Context) error
}

type Derivatives struct {
	OI       []any
	Current  map[string]any
	Settled  []any
	Interval any
	Mark     any
}

type Venue interface {
	Discover(ctx context.Context) (map[string]any, error)
	Klines(ctx context.Context, start, end *time.Time) ([]any, error)
	Ticker(ctx context.Context) (map[string]any, error)
	Derivatives(ctx context.Context) (*Derivatives, error)
	Trades(ctx context.Context, start, end *time.Time, cursor any) ([]any, any, error)
	OIHistory(ctx context.Context, start, end time.Time, cursor string) ([]any, string, error)
	DepthSnapshot(ctx context.Context) (map[string]any, error)
	IndependentBook(ctx context.Context, stream marketdata.Book) (books.SecondPath, error)
	RecentTrades(ctx context.Context, limit int) ([]any, error)
}

type Venues interface {
	Venue(inst *venue.Instrument, priority int) Venue
	FXRate(ctx context.Context, quote string) (string, error)
}

type Conn interface {
	ReadMessage() (int, []byte, error)
	WriteMessage(messageType int, data []byte) error
	WriteControl(messageType int, data []byte, deadline time.Time) error
	SetPongHandler(h func(appData string) error)
	Close() error
}

type Dialer func(ctx context.Context, url string) (Conn, error)

type steady struct{ clock.Clock }

func (s steady) Monotonic() time.Duration { return s.Mono() }

type Options struct {
	Instruments map[string]*venue.Instrument
	Order       []string
	Tokens      map[string]map[string]any
	Thresholds  map[string]any
	Writer      string
	CanWrite    func() bool
	Leading     <-chan struct{}
	Raw         RawTrades
	Log         *slog.Logger
}

type RawTrades interface {
	Add(t *normalize.Trade)
	Flush(ctx context.Context, now time.Time) error
}

func (o *Options) Threshold(name string, def float64) float64 {
	v, ok := o.Thresholds[name]
	if !ok || v == nil {
		return def
	}
	d, err := pyval.Decimal(v)
	if err != nil {
		return def
	}
	return d.Float64()
}

const (
	WindowBefore   = 24 * time.Hour
	WindowAfter    = 72 * time.Hour
	RepairChunk    = time.Hour
	ReferenceSpan  = 24 * time.Hour
	BybitRecent    = time.Hour
	HandoffRetry   = 15 * time.Second
	HandoffRetries = 2
	HotPollS       = 30.0
	HotTickerS     = 20.0
	RepairSlots    = 3
	CursorLookback = 48 * time.Hour

	rawFlushEvery = 5 * time.Second
	targetsEvery  = 5 * time.Second
	flushLimit    = 20 * time.Second
)

var ReferenceVenues = []string{"binance", "coinbase", "okx", "kraken", "bybit"}

var NoTradeHistory = map[string]string{"hyperliquid": "NO_LISTED_TRADE_BACKFILL"}

const (
	BybitLimit       = "SOURCE_LIMIT: Bybit recent-trade lists only the last 1000 prints"
	RepairIncomplete = "REST_REPAIR_INCOMPLETE"
)

var ErrStopped = errors.New("capture stopped")

func text(v any) string {
	if v == nil {
		return ""
	}
	return pyval.Str(v)
}
