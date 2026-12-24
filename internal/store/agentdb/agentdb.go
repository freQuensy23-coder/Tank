package agentdb

import (
	"context"
	"encoding/json"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

type Refusal struct {
	Tool    string
	Content json.RawMessage
	At      time.Time
}

type MoveReason int

const (
	MoveMerge MoveReason = iota
	MoveFailure
)

type StallFacts struct {
	Waiting          int
	OldestWaiting    *time.Time
	Running          int
	RunningSince     *time.Time
	ModelCallsWithin int
}

func Session(ctx context.Context, q store.Querier, sessionID string) (*rows.Session, error) {
	panic("not implemented")
}
func OpenFor(ctx context.Context, q store.Querier, eventID string) (*rows.Session, error) {
	panic("not implemented")
}
func LockSessions(ctx context.Context, tx store.Tx, ids ...string) (map[string]rows.Session, error) {
	panic("not implemented")
}
func AddSession(ctx context.Context, tx store.Tx, s rows.Session) error  { panic("not implemented") }
func SaveSession(ctx context.Context, tx store.Tx, s rows.Session) error { panic("not implemented") }
func Runnable(ctx context.Context, q store.Querier, now time.Time, busy []string, n int) ([]string, error) {
	panic("not implemented")
}

func AddInput(ctx context.Context, tx store.Tx, m rows.Message) (added bool, err error) {
	panic("not implemented")
}
func Waiting(ctx context.Context, q store.Querier, sessionID string) ([]rows.Message, error) {
	panic("not implemented")
}
func Take(ctx context.Context, tx store.Tx, messageID int64, content json.RawMessage) (*rows.Message, error) {
	panic("not implemented")
}
func MoveWaiting(ctx context.Context, tx store.Tx, from, to string, why MoveReason) (moved []rows.Message, err error) {
	panic("not implemented")
}
func DropWaiting(ctx context.Context, tx store.Tx, sessionID string) (dropped []rows.Message, err error) {
	panic("not implemented")
}

func Append(ctx context.Context, tx store.Tx, m rows.Message) (seq int32, err error) {
	panic("not implemented")
}
func View(ctx context.Context, q store.Querier, sessionID string) ([]rows.Message, error) {
	panic("not implemented")
}
func Result(ctx context.Context, q store.Querier, sessionID, callID string) (*rows.Message, error) {
	panic("not implemented")
}
func LastResult(ctx context.Context, q store.Querier, sessionIDs []string, tool string, statuses ...rows.ToolStatus) (*rows.Message, error) {
	panic("not implemented")
}
func Refusals(ctx context.Context, q store.Querier, sessionID string, afterSeq int32) ([]Refusal, error) {
	panic("not implemented")
}
func AnalysisNumber(ctx context.Context, q store.Querier, sessionID, itemID string) (int, error) {
	panic("not implemented")
}
func Stall(ctx context.Context, q store.Querier, since time.Time) (StallFacts, error) {
	panic("not implemented")
}
func DeleteOld(ctx context.Context, q store.Querier, closedBefore time.Time, n int) (int64, error) {
	panic("not implemented")
}
