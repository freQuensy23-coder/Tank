package rows

type (
	ItemStatus     string
	Lifecycle      string
	SessionStatus  string
	MessageKind    string
	ToolStatus     string
	WatchKind      string
	WatchStatus    string
	TelegramKind   string
	TelegramStatus string
	Direction      string
	SheetStatus    string
	BackfillStatus string
	CardKind       string
	SupplyKind     string
	Precision      string
	EventClass     string
	EvidenceLink   string
)

const (
	ItemBaseline    ItemStatus = "BASELINE"
	ItemEvidence    ItemStatus = "EVIDENCE"
	ItemNew         ItemStatus = "NEW"
	ItemDuplicate   ItemStatus = "DUPLICATE"
	ItemFilteredOut ItemStatus = "FILTERED_OUT"
	ItemWithAgent   ItemStatus = "WITH_AGENT"
	ItemDone        ItemStatus = "DONE"
	ItemFailed      ItemStatus = "FAILED"
	ItemExpired     ItemStatus = "EXPIRED"

	LifecycleOpen        Lifecycle = "OPEN"
	LifecycleClosed      Lifecycle = "CLOSED"
	LifecycleInvalidated Lifecycle = "INVALIDATED"
	LifecycleMerged      Lifecycle = "MERGED"

	SessionOpen   SessionStatus = "OPEN"
	SessionClosed SessionStatus = "CLOSED"
	SessionFailed SessionStatus = "FAILED"

	MessageInput      MessageKind = "INPUT"
	MessageAssistant  MessageKind = "ASSISTANT"
	MessageToolResult MessageKind = "TOOL_RESULT"
	MessageSummary    MessageKind = "SUMMARY"

	ToolOK      ToolStatus = "OK"
	ToolRefused ToolStatus = "REFUSED"
	ToolError   ToolStatus = "ERROR"

	WatchMetric    WatchKind = "METRIC"
	WatchReview    WatchKind = "REVIEW"
	WatchMilestone WatchKind = "MILESTONE"
	WatchSchedule  WatchKind = "SCHEDULE"

	WatchArmed     WatchStatus = "ARMED"
	WatchFired     WatchStatus = "FIRED"
	WatchConfirmed WatchStatus = "CONFIRMED"
	WatchExpired   WatchStatus = "EXPIRED"
	WatchCancelled WatchStatus = "CANCELLED"

	Out Direction = "OUT"
	In  Direction = "IN"

	TelegramCard          TelegramKind = "CARD"
	TelegramItem          TelegramKind = "ITEM"
	TelegramNotice        TelegramKind = "NOTICE"
	TelegramAnswer        TelegramKind = "ANSWER"
	TelegramFile          TelegramKind = "FILE"
	TelegramSheetProposal TelegramKind = "SHEET_PROPOSAL"
	TelegramQuestion      TelegramKind = "QUESTION"

	TelegramPending    TelegramStatus = "PENDING"
	TelegramSent       TelegramStatus = "SENT"
	TelegramFailed     TelegramStatus = "FAILED"
	TelegramSuperseded TelegramStatus = "SUPERSEDED"
	TelegramNew        TelegramStatus = "NEW"
	TelegramHandled    TelegramStatus = "HANDLED"
	TelegramRefused    TelegramStatus = "REFUSED"
)

const (
	CardPreliminary CardKind = "PRELIMINARY"
	CardPartial     CardKind = "PARTIAL"
	CardFull        CardKind = "FULL"
	CardUpdate      CardKind = "UPDATE"
	CardFirst       CardKind = "FIRST"

	SheetProposed SheetStatus = "PROPOSED"
	SheetApproved SheetStatus = "APPROVED"
	SheetRejected SheetStatus = "REJECTED"
	SheetStale    SheetStatus = "STALE"

	BackfillPending  BackfillStatus = "PENDING"
	BackfillRunning  BackfillStatus = "RUNNING"
	BackfillComplete BackfillStatus = "COMPLETE"
	BackfillPartial  BackfillStatus = "PARTIAL"
	BackfillFailed   BackfillStatus = "FAILED"

	ClassLow      EventClass = "LOW"
	ClassMaterial EventClass = "MATERIAL"
	ClassMajor    EventClass = "MAJOR"
	ClassShock    EventClass = "STRUCTURAL_SHOCK"

	PrecisionExact   Precision = "EXACT"
	PrecisionHour    Precision = "HOUR"
	PrecisionDay     Precision = "DAY"
	PrecisionUnknown Precision = "UNKNOWN"

	LinkOrigin        EvidenceLink = "ORIGIN"
	LinkCorroboration EvidenceLink = "CORROBORATION"
	LinkStateUpdate   EvidenceLink = "STATE_UPDATE"
	LinkContradiction EvidenceLink = "CONTRADICTION"
	LinkDenial        EvidenceLink = "DENIAL"

	SupplyInventory      SupplyKind = "EXCHANGE_INVENTORY"
	SupplyWalletFlows    SupplyKind = "WALLET_FLOWS"
	SupplyUnlocks        SupplyKind = "UNLOCKS"
	SupplyLending        SupplyKind = "LENDING"
	SupplyChainLiquidity SupplyKind = "CHAIN_LIQUIDITY"
	SupplyFundamentals   SupplyKind = "FUNDAMENTALS"
)

const (
	PrefixItem     = "ITM-"
	PrefixEvent    = "EVT-"
	PrefixReading  = "OBS-"
	PrefixAnalysis = "MTA-"
	PrefixWatch    = "CND-"
	PrefixEdge     = "EDG-"
	PrefixCall     = "CAL-"
	PrefixSession  = "SES-"
)
