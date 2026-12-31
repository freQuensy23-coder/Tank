package scenario

import (
	"context"
	"strconv"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/eventtools/compute"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/store/agentdb"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
	"github.com/freQuensy23-coder/Tank/internal/store/telegramdb"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

var (
	_ compute.MarketPort = (*Market)(nil)
	_ compute.TruthPort  = (*Truth)(nil)
)

type Market struct {
	Captured []string
	Anchors  []contracts.Anchor
	Err      error
}

func (m *Market) Escalate(
	_ context.Context, _ string, tokenIDs []string, anchor contracts.Anchor, _ time.Time,
) error {
	m.Captured = append(m.Captured, tokenIDs...)
	m.Anchors = append(m.Anchors, anchor)
	return m.Err
}

type Truth struct {
	Fresh   map[string]record.Record
	Before  func()
	Err     error
	Cutoffs []time.Time
	world   *World
}

func (t *Truth) Compute(_ context.Context, _, tokenID string, cutoff time.Time) (*rows.Analysis, error) {
	t.Cutoffs = append(t.Cutoffs, cutoff)
	if t.Before != nil {
		t.Before()
	}
	if t.Err != nil {
		return nil, t.Err
	}
	analysis := t.world.AddTruth(tokenID, cutoff, t.Fresh[tokenID])
	return &analysis, nil
}

func (w *World) AddTruth(token string, cutoff time.Time, truth record.Record) rows.Analysis {
	w.T.Helper()
	w.truths++
	view := record.CloneRecord(truth)
	if view == nil {
		view = record.Record{}
	}
	view["cutoff"], view["token_id"] = timeprec.ISO(cutoff), token
	if _, given := view["cutoff_prec"]; !given {
		view["cutoff_prec"] = "BUCKET(1m)"
	}
	analysis := rows.Analysis{
		AnalysisID: "MTA-" + strconv.Itoa(w.truths), EventID: Event, TokenID: token, Cutoff: cutoff,
		CreatedAt: w.Clock.Now().Add(time.Duration(w.truths) * time.Microsecond), Truth: view, Build: "build",
	}
	w.InTx(func(ctx context.Context, tx store.Tx) error { return eventsdb.AddAnalysis(ctx, tx, analysis) })
	return analysis
}

type Outbox struct {
	contracts.Outbox
	Woken int
	Err   error
	clock clock.Clock
}

func (o *Outbox) Enqueue(ctx context.Context, tx store.Tx, m contracts.OutMessage) (int64, bool, error) {
	if o.Err != nil {
		return 0, false, o.Err
	}
	return telegramdb.Enqueue(ctx, tx, rows.TelegramMessage{
		Direction: rows.Out, Kind: m.Kind, DedupKey: m.Key, ChatID: m.ChatID, EventID: &m.EventID,
		SessionID: &m.SessionID, DecisionID: &m.DecisionID, NextAttemptAt: m.NotBefore, CreatedAt: o.clock.Now(),
	})
}

func (o *Outbox) Wake() { o.Woken++ }

type Sessions struct {
	contracts.Sessions
	Whole  []bool
	Err    error
	folder string
}

func (s *Sessions) Folder(string) string { return s.folder }

func (s *Sessions) HandOver(ctx context.Context, tx store.Tx, itemID, _, toEventID string, whole bool) error {
	if s.Err != nil {
		return s.Err
	}
	s.Whole = append(s.Whole, whole)
	target, err := agentdb.OpenFor(ctx, tx, toEventID)
	if err != nil {
		return err
	}
	return newsdb.MoveItem(ctx, tx, []string{itemID}, toEventID, target.SessionID)
}

type OpsCards struct {
	contracts.OpsCards
	Articles []string
	Err      error
}

func (o *OpsCards) Items(_ context.Context, _ store.Tx, ids ...string) error {
	o.Articles = append(o.Articles, ids...)
	return o.Err
}

type Notices struct {
	contracts.Notices
	Dates []string
	Err   error
}

func (n *Notices) DateDecided(_ context.Context, _ store.Tx, _ rows.Decision, statement, milestone string) error {
	n.Dates = append(n.Dates, milestone+": "+statement)
	return n.Err
}

type Sheets struct {
	contracts.TokenSheets
	Asked []contracts.ToolCall
}

func (s *Sheets) Propose(
	_ context.Context, _ store.Tx, call contracts.ToolCall, args record.Record,
) (record.Record, error) {
	s.Asked = append(s.Asked, call)
	return record.Record{"status": "PENDING_HUMAN_APPROVAL", "token_id": args["token_id"], "applied": false}, nil
}
