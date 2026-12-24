package rawstore

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/freQuensy23-coder/Tank/capture/internal/normalize"
	"github.com/freQuensy23-coder/Tank/capture/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/pyjson"
)

const Table = "mkt.trades"

type Inserter interface {
	Insert(ctx context.Context, table string, lines [][]byte) error
}

type Trades struct {
	ch           Inserter
	clock        clock.Clock
	code, config string
	log          *slog.Logger
	mu           sync.Mutex
	buf          [][]byte
	stamps       map[string]time.Time
}

const (
	stampKeep = 26 * time.Hour
	flushTime = 60 * time.Second
)

var restStamped = map[string]bool{"coinbase": true, "kraken": true}

func New(ch Inserter, clk clock.Clock, code, config string, log *slog.Logger) *Trades {
	return &Trades{ch: ch, clock: clk, code: code, config: config, log: log}
}

func text(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		return x
	case fmt.Stringer:
		return x.String()
	}
	return pyjson.Canonical(v)
}

func chTime(v any) any {
	s, ok := v.(string)
	if !ok || s == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return nil
	}
	return t.UTC().Format("2006-01-02 15:04:05.000000")
}

func (t *Trades) Row(tr *normalize.Trade, version uint64) map[string]any {
	rec := tr.Record()
	row := map[string]any{"_version": version, "code_version": t.code, "config_version": t.config}
	for _, name := range []string{
		"instrument_id", "trade_id", "token_id", "venue", "market_type", "venue_symbol", "side",
		"price", "qty_native", "quote_notional", "notional_usd", "quote_asset", "usd_reason",
		"metric_key", "trade_aggregation", "raw_first_id", "raw_last_id", "sequence",
		"sequence_semantics", "capture_source", "ts_prec", "ts_prec_reason",
		"received_ts_prec", "received_ts_prec_reason",
	} {
		row[name] = text(rec[name])
	}
	row["ts"] = chTime(rec["ts"])
	row["received_ts"] = chTime(rec["received_ts"])
	return row
}

func (t *Trades) stamp(tr *normalize.Trade) *normalize.Trade {
	if !restStamped[tr.Venue] {
		return tr
	}
	key := tr.InstrumentID + "\x00" + tr.TradeID
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stamps == nil {
		t.stamps = map[string]time.Time{}
	}
	first, ok := t.stamps[key]
	if !ok {
		t.stamps[key] = tr.TS
		return tr
	}
	if first.Equal(tr.TS) {
		return tr
	}
	same := *tr
	same.TS = first
	return &same
}

func (t *Trades) Add(tr *normalize.Trade) {
	tr = t.stamp(tr)
	line, err := json.Marshal(t.Row(tr, uint64(t.clock.Now().UnixNano())))
	if err != nil {
		t.log.Warn("raw trade not stored", "instrument", tr.InstrumentID, "error", err.Error())
		return
	}
	t.mu.Lock()
	t.buf = append(t.buf, line)
	t.mu.Unlock()
}

func (t *Trades) Flush(ctx context.Context, now time.Time) error {
	t.mu.Lock()
	lines := t.buf
	t.buf = nil
	for key, ts := range t.stamps {
		if ts.Before(now.Add(-stampKeep)) {
			delete(t.stamps, key)
		}
	}
	t.mu.Unlock()
	if len(lines) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, flushTime)
	defer cancel()
	left, err := t.insert(ctx, lines)
	if err != nil {
		t.mu.Lock()
		t.buf = append(left, t.buf...)
		t.mu.Unlock()
	}
	return err
}

func identity(line []byte) string {
	var trade struct {
		Instrument string `json:"instrument_id"`
		ID         string `json:"trade_id"`
	}
	if err := json.Unmarshal(line, &trade); err != nil {
		return ""
	}
	return trade.Instrument + "|" + trade.ID
}

func (t *Trades) insert(ctx context.Context, lines [][]byte) (left [][]byte, err error) {
	err = t.ch.Insert(ctx, Table, lines)
	class, refused := store.Refused(err)
	switch {
	case err == nil:
		return nil, nil
	case !refused:
		return lines, err
	case len(lines) == 1:
		t.log.Error("raw trade refused and dropped", "table", Table, "class", class, "row", identity(lines[0]))
		return nil, nil
	}
	half := len(lines) / 2
	if left, err := t.insert(ctx, lines[:half]); err != nil {
		return slices.Concat(left, lines[half:]), err
	}
	return t.insert(ctx, lines[half:])
}
