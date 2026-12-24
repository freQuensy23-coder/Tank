package eventdom

import (
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

const (
	SeverityFatal      = "FATAL"
	SeverityUnresolved = "UNRESOLVED"

	FactMilestone = "MILESTONE"
	FactRelation  = "RELATION"

	OriginDecision = "DECISION"
	OriginAnalyst  = "ANALYST"
)

type StageChange struct {
	Stage     string
	ReadingID string
	At        time.Time
}

type Derived struct {
	OpenCalls         []rows.Call
	UntoldCalls       []rows.Call
	UntoldMilestones  []rows.Watch
	NewestByToken     map[string]rows.Analysis
	NewestDecidedOnes map[string]rows.Analysis
}

type Condition struct {
	TokenID, Role, Text string
	Expr                record.Record
	ExpiresAt           time.Time
}

type WatchPlan struct {
	Keep   []string
	Cancel []string
	Add    []rows.Watch
}

type References struct {
	OpenCallTokens  map[string]bool
	LiveWatchTokens map[string]bool
	CardTokens      map[string]bool
}

func (r References) names(tokenID string) bool {
	return r.OpenCallTokens[tokenID] || r.LiveWatchTokens[tokenID] || r.CardTokens[tokenID]
}
