package pipeline

import (
	"fmt"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/rows"
)

func TestTheSubjectsOfAnItemComeFromItsTitleFirst(t *testing.T) {
	views := testViews(t)
	for _, c := range []struct{ title, body, want string }{
		{"Worldcoin wins a contract", "Bitcoin rose. Aave and Uniswap fell.", "[{world Worldcoin [world:WLD] true} {bitcoin Bitcoin [bitcoin:BTC] false}]"},
		{"Coinbase and Kraken list Aave", "Bitcoin rose.", "[{aave Aave [aave:AAVE] true} {coinbase Coinbase [] true}]"},
		{"A bank opens", "$WLD rises", "[{world Worldcoin [world:WLD] false}]"},
		{"A bank opens", "Nothing known", "[]"},
	} {
		got := fmt.Sprint(views.Subjects(rows.Item{ItemID: "ITM-1", SourceID: "S01", Title: &c.title, Body: &c.body}))
		if got != c.want {
			t.Errorf("%s: got %s, want %s", c.title, got, c.want)
		}
	}
}
