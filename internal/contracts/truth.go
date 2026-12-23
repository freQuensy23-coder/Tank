package contracts

import (
	"context"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/condexpr"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type Truth interface {
	Assess(ctx context.Context, eventID, tokenID string, cutoff *timeprec.Timestamp) (record.Record, error)
	ConditionValues(ctx context.Context, eventID, tokenID string, cutoff timeprec.Timestamp, reqs []condexpr.Requirement) (record.Record, error)
	Measure(ctx context.Context, snapshot record.Record) (record.Record, error)
	BenchmarkReaction(ctx context.Context, spotInstruments []string, start, end time.Time) (record.Record, error)
}

type DecisionInput struct {
	Event       record.Record
	Assessment  record.Record
	Beneficiary record.Record
	MarketTruth record.Record
	OpenCall    record.Record
	Conditions  []record.Record
}

type DecisionEngine interface {
	Evaluate(in DecisionInput) (record.Record, error)
	IsPositive(action string) bool
}

type Gate struct {
	OK     bool
	Reason string
}

type AlertGateInput struct {
	Event             record.Record
	Assessment        record.Record
	Previous          record.Record
	Decisions         []record.Record
	Now               time.Time
	CompletingPartial bool
}

type CardInput struct {
	Event         record.Record
	Assessment    record.Record
	Beneficiaries []record.Record
	Decisions     []record.Record
	MarketTruths  []record.Record
	Kind          string
	What          string
	Verdict       string
	Why           []string
	Unconfirmed   string
}

type Cards interface {
	AlertGate(in AlertGateInput) (Gate, error)
	PreliminaryGate(event, assessment, previous record.Record, previousFailed bool) (Gate, error)
	PublicationImmediate(event, assessment, previous record.Record, decisions []record.Record) (bool, error)
	Compose(in CardInput) (string, error)
	RichMessage(text string, assessment record.Record) (record.Object, error)
	LegacyHTML(text string) string
	RichText(value any) string
	MessageText(message record.Record) string
	ScoreSummary(assessment record.Record) string
}
