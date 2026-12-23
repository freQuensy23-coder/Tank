package queue

import (
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type Kind string

const (
	FilterItem      Kind = "FILTER_ITEM"
	RouteItem       Kind = "ROUTE_ITEM"
	AgentMessage    Kind = "AGENT_MESSAGE"
	EscalateTokens  Kind = "ESCALATE_TOKENS"
	RunMarketTruth  Kind = "RUN_MARKET_TRUTH"
	Deliver         Kind = "DELIVER"
	EvalConditions  Kind = "EVAL_CONDITIONS"
	MilestoneCheck  Kind = "MILESTONE_CHECK"
	ReactionCapture Kind = "REACTION_CAPTURE"
	ScoutReview     Kind = "SCOUT_REVIEW"
	TelegramAnswer  Kind = "TELEGRAM_ANSWER"
)

type Status string

const (
	Queued  Status = "QUEUED"
	Running Status = "RUNNING"
	Done    Status = "DONE"
	Failed  Status = "FAILED"
	Expired Status = "EXPIRED"
)

func (s Status) terminal() bool { return s == Done || s == Failed || s == Expired }

type Job struct{ Doc record.Record }

func (j Job) ID() string             { return record.Str(j.Doc, "job_id") }
func (j Job) Kind() Kind             { return Kind(record.Str(j.Doc, "type")) }
func (j Job) IdemKey() string        { return record.Str(j.Doc, "idem_key") }
func (j Job) Status() Status         { return Status(record.Str(j.Doc, "status")) }
func (j Job) Payload() record.Record { return record.Map(j.Doc, "payload") }
func (j Job) Attempts() int          { return j.number("attempts") }
func (j Job) MaxAttempts() int       { return j.number("max_attempts") }
func (j Job) Priority() int          { return j.number("priority") }
func (j Job) LastError() string      { return record.Str(j.Doc, "last_error") }

func (j Job) RunAfter() (time.Time, bool)  { return j.instant("run_after") }
func (j Job) ExpiresAt() (time.Time, bool) { return j.instant("expires_at") }

func (j Job) DependsOn() []string { return record.Strings(j.Payload(), "_depends_on") }

func (j Job) Result() (value any, present bool) {
	value, present = j.Doc["result"]
	return value, present
}

func (j Job) number(key string) int {
	value, _ := record.Int(j.Doc, key)
	return int(value)
}

func (j Job) instant(key string) (time.Time, bool) {
	if j.Doc[key] == nil {
		return time.Time{}, false
	}
	at, err := timeprec.ParseTime(j.Doc[key])
	return at, err == nil
}

func (j Job) expiredAt(now time.Time) bool {
	at, ok := j.ExpiresAt()
	return ok && !at.After(now)
}
