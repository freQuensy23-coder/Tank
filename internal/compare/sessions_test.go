package compare

import (
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
)

func TestACallGetsTheNewestItemOfItsOwnSession(t *testing.T) {
	t.Parallel()
	p := &player{
		owners: map[string]string{"ITM-1": "SES-1", "ITM-2": "SES-1", "ITM-3": "SES-2"},
		latest: map[string]string{"SES-1": "ITM-2", "SES-2": "ITM-3"},
	}
	for _, c := range []struct{ session, given, want string }{
		{"SES-1", "ITM-3", "ITM-2"},
		{"SES-2", "ITM-3", "ITM-3"},
		{"SES-1", "ITM-1", "ITM-1"},
		{"SES-1", "ITM-9", "ITM-9"},
		{"SES-3", "ITM-3", "ITM-3"},
	} {
		p.session = c.session
		if got := p.owned(contracts.ToolCall{ItemID: c.given}).ItemID; got != c.want {
			t.Errorf("session %s, item %s: got %s, want %s", c.session, c.given, got, c.want)
		}
	}
}
