package capture

import (
	"cmp"
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/flow"
	"github.com/freQuensy23-coder/Tank/internal/marketdata"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store/capturedb"
)

type testClock struct {
	mu     sync.Mutex
	t      time.Time
	t0     time.Time
	asleep map[time.Duration]int
}

func newTestClock(at time.Time) *testClock {
	return &testClock{t: at, t0: at, asleep: map[time.Duration]int{}}
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) Mono() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t.Sub(c.t0)
}

func (c *testClock) Sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	c.mu.Lock()
	c.asleep[d]++
	c.mu.Unlock()
	<-ctx.Done()
	return ctx.Err()
}

func (c *testClock) Jitter(low, _ time.Duration) time.Duration { return low }

func (c *testClock) sleeping(d time.Duration) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.asleep[d]
}

func (c *testClock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

func (c *testClock) forward(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if t.After(c.t) {
		c.t = t
	}
}

type memStore struct {
	mu       sync.Mutex
	queued   []marketdata.Row
	bars     map[flow.Key]marketdata.FlowBar
	rows     map[string]marketdata.Row
	barsPut  int
	flushes  int
	flushErr error
	reading  error
}

func newMemStore() *memStore {
	return &memStore{bars: map[flow.Key]marketdata.FlowBar{}, rows: map[string]marketdata.Row{}}
}

func (m *memStore) Sink(row marketdata.Row) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.queued = append(m.queued, row)
}

func (m *memStore) Flush(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.flushes++
	if m.flushErr != nil {
		return m.flushErr
	}
	for _, row := range m.queued {
		bar, isBar := row.(marketdata.FlowBar)
		if !isBar {
			m.rows[row.Key()] = row
			continue
		}
		key := flow.KeyOf(bar.InstrumentID, bar.MinuteStart)
		stored, had := m.bars[key]
		changed := true
		if had {
			bar, changed = flow.Supersede(stored, bar)
		}
		if changed {
			m.bars[key] = bar
			m.barsPut++
		}
	}
	m.queued = nil
	return nil
}

func (m *memStore) FlowBars(ctx context.Context, iid string, start, end time.Time) ([]marketdata.FlowBar, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var found []marketdata.FlowBar
	for key, bar := range m.bars {
		if key.IID == iid && !bar.MinuteStart.Before(start) && bar.MinuteStart.Before(end) {
			found = append(found, bar)
		}
	}
	slices.SortFunc(found, func(a, b marketdata.FlowBar) int { return a.MinuteStart.Compare(b.MinuteStart) })
	return found, m.reading
}

func (m *memStore) FlowBar(_ context.Context, iid string, minute time.Time) (marketdata.FlowBar, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	bar, stored := m.bars[flow.KeyOf(iid, minute)]
	return bar, stored, m.reading
}

func (m *memStore) Klines(_ context.Context, iid string, start, end time.Time) ([]marketdata.Kline, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var found []marketdata.Kline
	for _, row := range m.rows {
		candle, ok := row.(marketdata.Kline)
		if ok && candle.InstrumentID == iid && !candle.OpenTime.Before(start) && candle.OpenTime.Before(end) {
			found = append(found, candle)
		}
	}
	slices.SortFunc(found, func(a, b marketdata.Kline) int { return a.OpenTime.Compare(b.OpenTime) })
	return found, m.reading
}

func (m *memStore) EarliestReading(_ context.Context, iid string, metric marketdata.Metric, source marketdata.SourcePath, start, end time.Time) (first time.Time, stored bool, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, row := range m.rows {
		r, ok := row.(marketdata.Reading)
		if !ok || r.InstrumentID != iid || r.Metric != metric || r.Source != source || r.TS.Before(start) || !r.TS.Before(end) {
			continue
		}
		if !stored || r.TS.Before(first) {
			first, stored = r.TS, true
		}
	}
	return first, stored, m.reading
}

func (m *memStore) LatestPrints(_ context.Context, ids []string, start time.Time) (map[string]marketdata.FlowBar, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	found := map[string]marketdata.FlowBar{}
	for key, bar := range m.bars {
		if bar.LastTrade != nil && slices.Contains(ids, key.IID) && !bar.MinuteStart.Before(start) &&
			bar.MinuteStart.After(found[key.IID].MinuteStart) {
			found[key.IID] = bar
		}
	}
	return found, m.reading
}

func (m *memStore) QuoteRates(context.Context, []string, time.Time) (map[time.Time]string, error) {
	return map[time.Time]string{}, m.reading
}

func (m *memStore) putBar(bar marketdata.FlowBar) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.bars[flow.KeyOf(bar.InstrumentID, bar.MinuteStart)] = bar
}

func (m *memStore) barsOf(iid string) map[time.Time]marketdata.FlowBar {
	found, _ := m.FlowBars(context.Background(), iid, time.Time{}, time.Unix(1<<40, 0))
	byMinute := map[time.Time]marketdata.FlowBar{}
	for _, bar := range found {
		byMinute[bar.MinuteStart] = bar
	}
	return byMinute
}

type finished struct {
	key    capturedb.TargetKey
	status rows.BackfillStatus
	reason string
}

type memOrders struct {
	mu       sync.Mutex
	clock    interface{ Now() time.Time }
	targets  []rows.Target
	claims   []capturedb.TargetKey
	finishes []finished
	reads    int
	failures int
	failure  error
	onFinish func()
}

func (o *memOrders) fails() bool {
	if o.failures == 0 {
		return false
	}
	o.failures--
	return true
}

func (o *memOrders) Active(context.Context) ([]rows.Target, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.reads++
	if o.fails() {
		return nil, o.failure
	}
	var found []rows.Target
	for _, target := range o.targets {
		if active(target, o.clock.Now()) {
			found = append(found, target)
		}
	}
	return found, nil
}

func (o *memOrders) DueBackfills(context.Context) ([]rows.Target, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.fails() {
		return nil, o.failure
	}
	var found []rows.Target
	for _, target := range o.targets {
		if target.BackfillStatus == rows.BackfillPending || target.BackfillStatus == rows.BackfillRunning {
			found = append(found, target)
		}
	}
	slices.SortStableFunc(found, func(a, b rows.Target) int {
		late := map[bool]int{false: 1, true: 0}
		return cmp.Compare(late[active(a, o.clock.Now())], late[active(b, o.clock.Now())])
	})
	return found, nil
}

func (o *memOrders) find(key capturedb.TargetKey) *rows.Target {
	for i := range o.targets {
		t := &o.targets[i]
		if t.EventID == key.EventID && t.TokenID == key.TokenID && t.Anchor.Equal(key.Anchor) {
			return t
		}
	}
	return nil
}

func (o *memOrders) ClaimBackfill(_ context.Context, key capturedb.TargetKey) (bool, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.fails() {
		return false, o.failure
	}
	o.claims = append(o.claims, key)
	target := o.find(key)
	if target != nil {
		target.BackfillStatus = rows.BackfillRunning
	}
	return target != nil, nil
}

func (o *memOrders) FinishBackfill(_ context.Context, key capturedb.TargetKey, status rows.BackfillStatus, reason string) (bool, error) {
	if o.onFinish != nil {
		o.onFinish()
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.fails() {
		return false, o.failure
	}
	o.finishes = append(o.finishes, finished{key, status, reason})
	target := o.find(key)
	if target != nil {
		target.BackfillStatus = status
		target.BackfillReason = &reason
	}
	return target != nil, nil
}

type journal struct {
	mu      sync.Mutex
	records []map[string]any
}

func (j *journal) Enabled(context.Context, slog.Level) bool { return true }
func (j *journal) WithAttrs([]slog.Attr) slog.Handler       { return j }
func (j *journal) WithGroup(string) slog.Handler            { return j }

func (j *journal) Handle(_ context.Context, r slog.Record) error {
	line := map[string]any{"msg": r.Message}
	r.Attrs(func(a slog.Attr) bool {
		line[a.Key] = a.Value.String()
		return true
	})
	j.mu.Lock()
	defer j.mu.Unlock()
	j.records = append(j.records, line)
	return nil
}

func (j *journal) lines(match map[string]any) []map[string]any {
	j.mu.Lock()
	defer j.mu.Unlock()
	var found []map[string]any
	for _, line := range j.records {
		same := true
		for name, want := range match {
			same = same && line[name] == want
		}
		if same {
			found = append(found, line)
		}
	}
	return found
}

func (j *journal) gaps(kind string) []map[string]any {
	return j.lines(map[string]any{"msg": "capture gap", "kind": kind})
}
