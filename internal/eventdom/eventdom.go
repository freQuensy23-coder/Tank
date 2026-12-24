package eventdom

import (
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store/eventsdb"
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

func FactID(readingID string, n int) string                      { panic("not implemented") }
func Facts(s eventsdb.Snapshot) []rows.Fact                      { panic("not implemented") }
func Contradictions(s eventsdb.Snapshot) []rows.Contradiction    { panic("not implemented") }
func Fatal(s eventsdb.Snapshot, tokenID string) bool             { panic("not implemented") }
func StageHistory(s eventsdb.Snapshot) []StageChange             { panic("not implemented") }
func LiveMilestones(s eventsdb.Snapshot) []rows.Watch            { panic("not implemented") }
func MilestoneFact(s eventsdb.Snapshot, w rows.Watch) *rows.Fact { panic("not implemented") }

func OwnTime(e rows.Event) (at time.Time, kind string)               { panic("not implemented") }
func Mentioned(e rows.Event) []string                                { panic("not implemented") }
func WithTokens(e rows.Event, mentioned []string) rows.Event         { panic("not implemented") }
func ApplyReading(e rows.Event, r *rows.Reading) (rows.Event, error) { panic("not implemented") }

func Retain(old, next rows.Beneficiaries, refs References) rows.Beneficiaries {
	panic("not implemented")
}
func LeastRepriced(b rows.Beneficiaries, newest map[string]rows.Analysis) rows.LeastRepriced {
	panic("not implemented")
}
func Reconcile(asked []Condition, existing []rows.Watch, now time.Time) WatchPlan {
	panic("not implemented")
}

func EventView(s eventsdb.Snapshot, d Derived) record.Record { panic("not implemented") }
func WatchView(w rows.Watch) record.Record                   { panic("not implemented") }
func Provenance(build string, s rows.Session) record.Record  { panic("not implemented") }
