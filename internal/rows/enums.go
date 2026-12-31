package rows

type (
	ItemStatus      string
	Lifecycle       string
	SessionStatus   string
	MessageKind     string
	ToolStatus      string
	MilestoneStatus string
	TelegramKind    string
	TelegramStatus  string
	Direction       string
	SheetStatus     string
	BackfillStatus  string
	SupplyKind      string
	Precision       string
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

	LifecycleOpen   Lifecycle = "OPEN"
	LifecycleClosed Lifecycle = "CLOSED"
	LifecycleMerged Lifecycle = "MERGED"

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

	MilestoneArmed     MilestoneStatus = "ARMED"
	MilestoneFired     MilestoneStatus = "FIRED"
	MilestoneCancelled MilestoneStatus = "CANCELLED"

	Out Direction = "OUT"
	In  Direction = "IN"

	TelegramAlert         TelegramKind = "ALERT"
	TelegramItem          TelegramKind = "ITEM"
	TelegramNotice        TelegramKind = "NOTICE"
	TelegramAnswer        TelegramKind = "ANSWER"
	TelegramFile          TelegramKind = "FILE"
	TelegramSheetProposal TelegramKind = "SHEET_PROPOSAL"
	TelegramQuestion      TelegramKind = "QUESTION"

	TelegramPending TelegramStatus = "PENDING"
	TelegramSent    TelegramStatus = "SENT"
	TelegramFailed  TelegramStatus = "FAILED"
	TelegramNew     TelegramStatus = "NEW"
	TelegramHandled TelegramStatus = "HANDLED"
	TelegramRefused TelegramStatus = "REFUSED"
)

const (
	SheetProposed SheetStatus = "PROPOSED"
	SheetApproved SheetStatus = "APPROVED"
	SheetRejected SheetStatus = "REJECTED"
	SheetStale    SheetStatus = "STALE"

	BackfillPending  BackfillStatus = "PENDING"
	BackfillRunning  BackfillStatus = "RUNNING"
	BackfillComplete BackfillStatus = "COMPLETE"
	BackfillPartial  BackfillStatus = "PARTIAL"
	BackfillFailed   BackfillStatus = "FAILED"

	PrecisionExact   Precision = "EXACT"
	PrecisionHour    Precision = "HOUR"
	PrecisionDay     Precision = "DAY"
	PrecisionUnknown Precision = "UNKNOWN"

	SupplyInventory      SupplyKind = "EXCHANGE_INVENTORY"
	SupplyWalletFlows    SupplyKind = "WALLET_FLOWS"
	SupplyUnlocks        SupplyKind = "UNLOCKS"
	SupplyLending        SupplyKind = "LENDING"
	SupplyChainLiquidity SupplyKind = "CHAIN_LIQUIDITY"
	SupplyFundamentals   SupplyKind = "FUNDAMENTALS"
)

const (
	PrefixItem      = "ITM-"
	PrefixEvent     = "EVT-"
	PrefixDecision  = "DEC-"
	PrefixMilestone = "MST-"
	PrefixAnalysis  = "MTA-"
	PrefixSession   = "SES-"
)
