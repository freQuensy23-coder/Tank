//go:build integration

package outbox

import (
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/opscard"
	"github.com/freQuensy23-coder/Tank/internal/opsnotice"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

type filtered struct{}

func (filtered) IsFiltered(string, string, string) bool { return true }

func assembled(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	gen, err := config.NewTestGeneration(config.Settings{TelegramToken: botToken, OpsProgressEnabled: true},
		map[string][]byte{"thresholds.yaml": []byte("update_rate_limit_s: 900\n"), "sources.yaml": []byte("sources: []\n")}, "test", "test")
	must(t, err)
	w.OpsCards, err = opscard.New(opscard.Deps{Gen: gen, Clock: w.clock, Policy: filtered{}, OpsChat: opsChat})
	must(t, err)
	w.Notices, err = opsnotice.New(opsnotice.Deps{Store: w.store, Gen: gen, Outbox: w.box, OpsChat: opsChat})
	must(t, err)
	w.execute(`UPDATE tank.items SET status = 'DONE', outcome = 'SESSION_FAILED', title = 'Fees & burn' WHERE item_id = 'I1'`)
	w.execute(`INSERT INTO tank.event_items (reading_id, item_id, event_id, link)
VALUES ('R1', 'I1', 'E1', 'ORIGIN')`)
	return w
}

func TestTheRealOpsCardIsDrawnWhenACardIsSent(t *testing.T) {
	w := assembled(t)
	id := w.publish(cardSpec{version: 1, kind: rows.CardFull, evidence: decisions(map[string]string{"a:A": start})})
	w.run()
	w.until(id, "SENT/1")
	same(t, w.query(`SELECT count(*)::text FROM tank.items WHERE item_id = 'I1' AND outcome IS NULL`), "1")
	w.rest(opsSpacing)
	w.until(w.itemRow("I1"), "SENT/0")
	if text := w.requests()[1].text(); !strings.Contains(text, "Fees &amp; burn") || !strings.Contains(text, "https://t.me/c/1/501") {
		t.Fatal(text)
	}
	w.rest(time.Hour)
	same(t, len(w.requests()), 2)
}

func TestTheRealNoticeOfALostCardIsSent(t *testing.T) {
	w := assembled(t)
	id := w.publish(cardSpec{version: 1, kind: rows.CardFull})
	w.clock.Advance(24 * time.Hour)
	w.run()
	w.until(id, "FAILED/1/EXPIRED")
	w.eventually(func() bool { return len(w.requests()) == 1 })
	same(t, w.texts(), []string{"Delivery failed: E1:1"})
	w.rest(opsSpacing)
	w.until(w.itemRow("I1"), "SENT/0")
}
