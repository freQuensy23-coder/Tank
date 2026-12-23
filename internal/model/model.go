package model

type Collection string

type ColumnType int

const (
	Text ColumnType = iota
	TextArray
	Int
	BigInt
	SmallInt
	Numeric
	Real
	Bool
	Timestamptz
	JSONB
	Char
)

type Column struct {
	Name     string
	Type     ColumnType
	Nullable bool
}

type TableSpec struct {
	Name       Collection
	Columns    []Column
	AppendOnly bool
	Serial     bool
	LeanKey    string
	Precision  map[string]string
	ClickHouse bool
}

func Spec(c Collection) (TableSpec, error)
func All() []TableSpec

const (
	SourceItems           Collection = "ingest.source_items"
	Events                Collection = "evt.events"
	EventObservations     Collection = "evt.event_observations"
	Claims                Collection = "evt.claims"
	StateChanges          Collection = "evt.state_changes"
	Assessments           Collection = "evt.ems_assessments"
	CaptureChains         Collection = "evt.capture_chains"
	BeneficiaryMaps       Collection = "evt.beneficiary_maps"
	BeneficiaryEdges      Collection = "evt.beneficiary_edges"
	Contradictions        Collection = "ana.contradictions"
	MarketTruth           Collection = "ana.market_truth"
	Decisions             Collection = "ana.decisions"
	Calls                 Collection = "ana.calls"
	WatchConditions       Collection = "ana.watch_conditions"
	Alerts                Collection = "out.alerts"
	Deliveries            Collection = "out.deliveries"
	OpsNotices            Collection = "out.ops_notices"
	OpsCards              Collection = "out.ops_cards"
	UserQuestions         Collection = "out.user_questions"
	EvidenceBundles       Collection = "out.evidence_bundles"
	ReactionCheckpoints   Collection = "out.reaction_checkpoints"
	Jobs                  Collection = "ops.jobs"
	AgentSessions         Collection = "ops.agent_sessions"
	ToolCalls             Collection = "ops.tool_calls"
	LLMUsage              Collection = "ops.llm_usage"
	SourceCheckpoints     Collection = "ops.source_checkpoints"
	SourceEscalations     Collection = "ops.source_escalations"
	SchedulerCheckpoints  Collection = "ops.scheduler_checkpoints"
	TelegramMessages      Collection = "ops.telegram_messages"
	TelegramFiles         Collection = "ops.telegram_files"
	TelegramFilePayloads  Collection = "ops.telegram_file_payloads"
	TierTransitions       Collection = "ops.capture_tier_transitions"
	HotTokens             Collection = "mkt.hot_tokens"
	BackfillRuns          Collection = "mkt.backfill_runs"
	CaptureRequests       Collection = "mkt.capture_requests"
	SupplyObs             Collection = "mkt.supply_obs"
	Unlocks               Collection = "mkt.unlocks"
	ExpansionProposals    Collection = "scout.expansion_proposals"
	Reviews               Collection = "qa.reviews"
	RegistrySources       Collection = "reg.sources"
	TokenContext          Collection = "reg.token_context"
	TokenContextProposals Collection = "reg.token_context_proposals"
)
