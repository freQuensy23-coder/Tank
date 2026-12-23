package model

const (
	CallOpen   = "OPEN"
	CallClosed = "CLOSED"
)

const (
	ClosedByExit    = "EXIT"
	ClosedByExpired = "EXPIRED"
)

const (
	ConditionArmed     = "ARMED"
	ConditionFired     = "FIRED"
	ConditionExpired   = "EXPIRED"
	ConditionCancelled = "CANCELLED"
)

const (
	FreshnessFresh  = "FRESH"
	FreshnessNormal = "NORMAL"
	FreshnessMedium = "MEDIUM"
	FreshnessPoor   = "POOR"
	FreshnessOld    = "OLD"
	FreshnessStale  = "STALE"
)

const (
	LadderEvent       = "EVENT"
	LadderIntegration = "INTEGRATION"
)

const (
	RelevanceAlways = "ALWAYS"
	RelevanceSend   = "SEND"
	RelevanceSkip   = "SKIP"
)

const (
	RouteNewSession = "NEW_SESSION"
	RouteAdded      = "ADDED"
)

const (
	SessionOpen   = "OPEN"
	SessionEnded  = "ENDED"
	SessionFailed = "FAILED"
)

const (
	TierHot  = "HOT"
	TierBase = "BASE"
)

const (
	ToolCallPending = "PENDING"
	ToolCallDone    = "DONE"
	ToolCallRefused = "REFUSED"
	ToolCallError   = "ERROR"
)

const (
	AlertPartial     = "PARTIAL"
	AlertFull        = "FULL"
	AlertUpdate      = "UPDATE"
	AlertPreliminary = "PRELIMINARY"
)

const (
	DeliveryGenerated = "GENERATED"
	DeliverySent      = "SENT"
	DeliveryFailed    = "FAILED"
)

const (
	NoticeAgentStall           = "AGENT_STALL"
	NoticeDeliveryFailed       = "DELIVERY_FAILED"
	NoticeEntryError           = "ENTRY_ERROR"
	NoticeEntryErrors          = "ENTRY_ERRORS"
	NoticeHeartbeat            = "HEARTBEAT"
	NoticeItemProgress         = "ITEM_PROGRESS"
	NoticeTokenContextProposal = "TOKEN_CONTEXT_PROPOSAL"
)

const (
	EscalationActive    = "ACTIVE"
	EscalationConfirmed = "CONFIRMED"
)

const (
	ProposalPending  = "PENDING"
	ProposalApproved = "APPROVED"
	ProposalRejected = "REJECTED"
)

const (
	PublishedExact          = "EXACT"
	PublishedBucket         = "BUCKET"
	PublishedCollectionOnly = "COLLECTION_ONLY"
)
