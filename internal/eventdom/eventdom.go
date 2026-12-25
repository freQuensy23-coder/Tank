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

type References struct {
	OpenCallTokens  map[string]bool
	LiveWatchTokens map[string]bool
	CardTokens      map[string]bool
}

func (r References) names(tokenID string) bool {
	return r.OpenCallTokens[tokenID] || r.LiveWatchTokens[tokenID] || r.CardTokens[tokenID]
}
