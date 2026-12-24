package captureapi

import (
	"encoding/json"
	"time"
)

const (
	RedirectsManual = "manual"
	RedirectsFollow = "follow"

	ReasonHostNotAllowed   = "FETCH_HOST_NOT_ALLOWED"
	ReasonMethodNotAllowed = "FETCH_METHOD_NOT_ALLOWED"
	ReasonRateLimited      = "RATE_LIMITED"
	ReasonFetchFailed      = "FETCH_FAILED"
	ReasonTooLarge         = "RESPONSE_TOO_LARGE"
	ReasonHostBanned       = "HOST_BANNED"
	ReasonBudgetExhausted  = "REQUEST_BUDGET_EXHAUSTED"
	ReasonNotLeader        = "NOT_LEADER"
	ReasonNoAnswer         = "NO_ANSWER"

	StreamStaleAfter = 30 * time.Second
)

type FetchRequest struct {
	Method    string            `json:"method"`
	URL       string            `json:"url"`
	SourceID  string            `json:"source_id"`
	Headers   map[string]string `json:"headers"`
	Params    map[string]string `json:"params"`
	Body      json.RawMessage   `json:"body"`
	Redirects string            `json:"redirects"`
}

type FetchResponse struct {
	StatusCode  int       `json:"status_code"`
	ContentType string    `json:"content_type"`
	Location    *string   `json:"location"`
	FetchedAt   time.Time `json:"fetched_at"`
	SHA256      string    `json:"sha256"`
	Body        string    `json:"body,omitempty"`
	BodyB64     []byte    `json:"body_b64,omitempty"`
}

type Failure struct {
	Reason     string  `json:"reason"`
	RetryAfter float64 `json:"retry_after,omitempty"`
}

type RepairRequest struct {
	TokenID  string    `json:"token_id"`
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	BudgetMS int64     `json:"budget_ms"`
}

type Repaired struct {
	IncompleteBefore int `json:"incomplete_before"`
	IncompleteAfter  int `json:"incomplete_after"`
}

type RepairResponse struct {
	Instruments map[string]Repaired `json:"instruments"`
}

type StreamState struct {
	InstrumentID   string     `json:"instrument_id"`
	TokenID        string     `json:"token_id"`
	Venue          string     `json:"venue"`
	MarketType     string     `json:"market_type"`
	Stream         string     `json:"stream"`
	State          string     `json:"state"`
	UpdatedAt      time.Time  `json:"updated_at"`
	ConnectedSince *time.Time `json:"connected_since"`
	LastMessageAt  *time.Time `json:"last_message_at"`
	WatermarkTS    *time.Time `json:"watermark_ts"`
	LastTradeID    *string    `json:"last_trade_id"`
	LastTradeTS    *time.Time `json:"last_trade_ts"`
	SealedThrough  *time.Time `json:"sealed_through"`
	RecentPolls    []string   `json:"recent_polls"`
}

type StreamsResponse struct {
	Now     time.Time     `json:"now"`
	Writer  string        `json:"writer"`
	Streams []StreamState `json:"streams"`
}
