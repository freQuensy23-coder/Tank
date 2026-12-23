package contracts

import (
	"context"
	"net/http"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type ModelTransport = http.RoundTripper

type EntryError struct {
	EntryIndex  *int
	Reason      string
	Error       string
	EntrySHA256 string
	Entry       record.Record
	ProposalID  string
	PayloadSHA  string
	Extra       record.Record
}

func (e EntryError) Record() record.Record {
	r := record.Record{"reason": e.Reason}
	if e.EntryIndex != nil {
		r["entry_index"] = *e.EntryIndex
	}
	for key, value := range map[string]string{
		"error": e.Error, "entry_sha256": e.EntrySHA256, "proposal_id": e.ProposalID, "payload_sha256": e.PayloadSHA,
	} {
		if value != "" {
			r[key] = value
		}
	}
	if e.Entry != nil {
		r["entry"] = e.Entry
	}
	for key, value := range e.Extra {
		r[key] = value
	}
	return r
}

type Parsed struct {
	Rows      []record.Record
	Errors    []EntryError
	WireCount int
}

type InstrumentPage struct {
	URL     string
	Payload []byte
}

type SourceParser interface {
	Text(html []byte) string
	Published(value any) (string, bool)
	TimestampFields(value any, field string, dateOnly bool) record.Record
	Feeds(payload []byte, sourceID string, feed record.Record) (Parsed, error)
	ArticleLinks(payload []byte, feed record.Record) ([]record.Record, error)
	PublisherCMSEntries(payload []byte) ([]record.Record, error)
	Article(payload []byte, sourceID string) (record.Record, error)
	JSONItems(payload []byte, sourceID string) (Parsed, error)
	Instruments(payload []byte, feed record.Record) (record.Record, error)
	InstrumentChanges(snapshot, previous record.Record, feed record.Record, pages []InstrumentPage, foundOn map[string]int, completedAt string) (rows []record.Record, digest string, err error)
	BinanceBody(value any) string
}

type XScan struct {
	Rows     []record.Record
	Cursors  map[string]string
	Failures []record.Record
	Gaps     []string
	Reports  []record.Record
	Failed   bool
}

type XPosts interface {
	Posts(ctx context.Context, url string, accounts []string, cursors map[string]string) (XScan, error)
	Check(ctx context.Context, accounts bool) ([]record.Record, error)
}

type CaptureRequest struct {
	Method    string
	URL       string
	Header    http.Header
	Body      []byte
	Priority  int
	Redirects int
	Deadline  time.Duration
}

type CaptureResponse struct {
	Status   int
	Header   http.Header
	Body     []byte
	FinalURL string
}

type RateLimitedError struct {
	Text          string
	RetryAfterRaw string
}

func (e *RateLimitedError) Error() string     { return e.Text }
func (e *RateLimitedError) ErrorKind() string { return "CaptureRateLimited" }

type ExchangeFetcher interface {
	Fetch(ctx context.Context, r CaptureRequest) (CaptureResponse, error)
}

type SourcePolicy interface {
	IsFilteredSource(sourceID, subtype, role string) bool
	InitialRelevance(sourceID, subtype, role string) record.Record
	ResolveAuthorOrganization(source, item record.Record) (string, error)
}

type Sources interface {
	PollOnce(ctx context.Context, sourceID string, recapture bool) (record.Record, error)
	Check(ctx context.Context, probe, accounts bool) ([]record.Record, error)
	Recapture(ctx context.Context, sourceID string, externalIDs []string, apply bool) (record.Record, error)
	Ingest(ctx context.Context, sourceID string, row record.Record) (record.Record, error)
	Service
}

type Pipeline interface {
	FilterItem(ctx context.Context, itemID string) (record.Record, error)
	RouteItem(ctx context.Context, itemID string) (record.Record, error)
	ItemView(item record.Record) record.Record
	EventView(event record.Record) record.Record
	Identities(item record.Record) []string
	CandidateEvents(ctx context.Context, db store.DB, item record.Record, at time.Time) ([]record.Record, error)
	ScoreKey(itemID string, binding record.Record, questions record.Record, state any) (string, error)
	Close(ctx context.Context) error
}

type UsageLedger interface {
	Get(ctx context.Context, key string) (row record.Record, found bool, err error)
	PutOnce(ctx context.Context, key string, row record.Record) (record.Record, error)
}

type ClassifierBinding struct {
	Provider       string
	Endpoint       string
	RequestModel   string
	ResolvedModels []string
	SemanticModel  string
}

type Classifier interface {
	Score(ctx context.Context, ledger UsageLedger, item record.Record, question string, state any) (float64, error)
	ItemState(item record.Record) any
	RoutingState(item, event record.Record) any
	SelectCandidates(item record.Record, events []record.Record) []record.Record
	Binding() ClassifierBinding
	PromptVersion() string
}

type Reactions interface {
	Ensure(ctx context.Context, db store.DB, event record.Record, now time.Time) error
	Capture(ctx context.Context, payload record.Record, waitForSlot bool) (record.Record, error)
	DetectLate(ctx context.Context, now time.Time) error
	RefreshAfterAssessment(ctx context.Context, truth record.Record) error
	Service
}

type Watch interface {
	Evaluate(ctx context.Context, cutoff timeprec.Timestamp) (record.Record, error)
	Close(ctx context.Context) error
}

type Scheduler interface {
	EvalConditions(ctx context.Context, payload record.Record) (record.Record, error)
	MilestoneCheck(ctx context.Context, payload record.Record) (record.Record, error)
	ExpireCalls(ctx context.Context, now time.Time) error
	Tick(ctx context.Context, now time.Time) error
	EscalateTokens(ctx context.Context, payload record.Record) error
	RunMarketTruth(ctx context.Context, payload record.Record) (record.Record, error)
	Service
}

type Maintenance interface {
	SyncRegistry(ctx context.Context) (map[string]int, error)
	ValidateRegistry() (record.Record, error)
	RetentionDue(ctx context.Context, now time.Time) (bool, error)
	RunRetention(ctx context.Context, now time.Time) (record.Record, error)
	PreservedDays(ctx context.Context) ([]string, error)
}
