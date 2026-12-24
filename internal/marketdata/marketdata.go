package marketdata

import (
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pydec"
)

type Metric string

const (
	OI              Metric = "OI"
	Mark            Metric = "MARK"
	Index           Metric = "INDEX"
	Volume24h       Metric = "VOLUME_24H"
	FundingSettled  Metric = "FUNDING_SETTLED"
	FundingEstimate Metric = "FUNDING_ESTIMATE"
)

type Instrument struct{ InstrumentID, TokenID, Venue string }

type Reading struct {
	Instrument
	Metric      Metric
	TS          time.Time
	Source      SourcePath
	Value       pydec.Dec
	ValueUSD    *pydec.Dec
	IntervalH   *pydec.Dec
	FundingTime *time.Time
	BucketS     *uint32
}

type Kline struct {
	Instrument
	OpenTime                time.Time
	O, H, L, C              pydec.Dec
	VolumeNative            pydec.Dec
	VolumeUSD, QuoteUSDRate *pydec.Dec
	Complete                bool
}

type FlowBar struct {
	Instrument
	MinuteStart                                     time.Time
	BuyQty, SellQty                                 pydec.Dec
	BuyUSD, SellUSD                                 *pydec.Dec
	NBuy, NSell                                     uint32
	SumSqQty                                        pydec.Dec
	H, L, C                                         *pydec.Dec
	SizeBuckets                                     *string
	BoundarySegments, ReferencePoints               *string
	LastTrade, FirstTradeID, LastTradeID, GapReason *string
	Complete                                        bool
}

type Book struct {
	Instrument
	ExchangeTS             time.Time
	Mid, SpreadBps         pydec.Dec
	Depth, RangeCoveredPct *string
	AskImpact              *string
	QuoteUSDRate           *pydec.Dec
	IntegrityOK            bool
	SecondPathConfirmed    bool
	IndependentREST        *string
}

type Liquidation struct {
	Instrument
	TS                 time.Time
	EventHash, Side    string
	QtyNative          pydec.Dec
	Price, NotionalUSD *pydec.Dec
	CompleteFeed       bool
}

type SourcePath string

func RestSource(path string, received bool) SourcePath      { panic("not implemented") }
func StreamSource(channel string, received bool) SourcePath { panic("not implemented") }
func (s SourcePath) Received() bool                         { panic("not implemented") }

type AskStep struct {
	USD       uint32  `json:"usd"`
	ImpactBps *string `json:"impact_bps"`
}

func AskAmounts() []uint32                                               { panic("not implemented") }
func EncodeAskImpact(steps []AskStep) (string, error)                    { panic("not implemented") }
func AskImpactAt(steps []AskStep, usd float64) (bps float64, known bool) { panic("not implemented") }
func EventHash(instrumentID string, ts time.Time, side string, price *pydec.Dec, qty pydec.Dec, nth int) string {
	panic("not implemented")
}

type Row interface {
	Table() string
	Key() string
	SameFacts(stored Row) bool
	Rounded() Row
	JSON(recordedAt time.Time, version uint64) []byte
}
