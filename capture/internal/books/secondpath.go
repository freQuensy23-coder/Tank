package books

import "github.com/freQuensy23-coder/Tank/internal/marketdata"

type Independent struct {
	Source             string `json:"source"`
	TS                 string `json:"ts"`
	ReceivedTS         string `json:"received_ts"`
	BestBid            string `json:"best_bid"`
	BestAsk            string `json:"best_ask"`
	Mid                string `json:"mid"`
	SpreadBps          string `json:"spread_bps"`
	PriceDivergenceBps string `json:"price_divergence_bps"`
	ToleranceBps       string `json:"tolerance_bps"`
	ToleranceMethod    string `json:"tolerance_method"`
}

type SecondPath struct {
	Confirmed bool
	REST      Independent
}

func (p SecondPath) Apply(row marketdata.Book) (marketdata.Book, error) {
	text, err := encoded(p.REST)
	if err != nil {
		return marketdata.Book{}, err
	}
	row.SecondPathConfirmed, row.IndependentREST = p.Confirmed, text
	return row, nil
}
