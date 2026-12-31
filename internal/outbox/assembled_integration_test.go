//go:build integration

package outbox

import (
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/opscard"
	"github.com/freQuensy23-coder/Tank/internal/opsnotice"
)

type filtered struct{}

func (filtered) IsFiltered(string, string, string) bool { return true }

func assembled(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	gen, err := config.NewTestGeneration(config.Settings{TelegramToken: botToken, OpsProgressEnabled: true},
		map[string][]byte{"sources.yaml": []byte("sources: []\n")}, "test", "test")
	must(t, err)
	w.OpsCards, err = opscard.New(opscard.Deps{Gen: gen, Clock: w.clock, Policy: filtered{}, OpsChat: opsChat})
	must(t, err)
	w.Notices, err = opsnotice.New(opsnotice.Deps{Store: w.store, Gen: gen, Outbox: w.box, OpsChat: opsChat})
	must(t, err)
	w.execute(`UPDATE tank.items SET status = 'DONE', title = 'Fees & burn', event_id = 'E1', session_id = 'S1' WHERE item_id = 'I1'`)
	return w
}

func TestTheRealOpsCardIsDrawnWhenAnAlertIsSent(t *testing.T) {
	w := assembled(t)
	id := w.publish("E1", "one")
	w.run()
	w.until(id, "SENT/1")
	w.rest(opsSpacing)
	w.until(w.itemRow("I1"), "SENT/0")
	if text := w.requests()[1].text(); !strings.Contains(text, "Fees &amp; burn") || !strings.Contains(text, "https://t.me/c/1/501") {
		t.Fatal(text)
	}
	w.rest(time.Hour)
	same(t, len(w.requests()), 2)
}

func TestTheRealNoticeOfALostAlertIsSent(t *testing.T) {
	w := assembled(t)
	id := w.publish("E1", "one")
	w.clock.Advance(24 * time.Hour)
	w.run()
	w.until(id, "FAILED/1/EXPIRED")
	w.eventually(func() bool { return len(w.requests()) == 1 })
	if text := w.requests()[0].text(); !strings.Contains(text, "D1") {
		t.Fatal(text)
	}
	w.rest(opsSpacing)
	w.until(w.itemRow("I1"), "SENT/0")
}
