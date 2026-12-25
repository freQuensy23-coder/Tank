package eventdom

import (
	"time"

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

type Derived struct{ UntoldMilestones []rows.Watch }
