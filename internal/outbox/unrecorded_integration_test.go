//go:build integration

package outbox

import (
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/rows"
)

func TestASendThatTheDatabaseRefusesToRecordDoesNotBlockItsLane(t *testing.T) {
	w := newWorld(t)
	w.answers(func(_ call, n int) (int, string) {
		if n == 1 {
			return 200, `{"ok":true,"result":{"message_id":0}}`
		}
		return 0, ""
	})
	lost := w.publish(cardSpec{version: 1, kind: rows.CardFull, evidence: decisions(map[string]string{"a:A": start})})
	next := w.publish(cardSpec{event: "E2", version: 1, kind: rows.CardFull})
	w.run()
	w.until(next, "SENT/1")
	same(t, w.status(lost), "FAILED/1/CheckViolation")
	same(t, w.openCalls(), "")
	w.eventually(func() bool { return len(w.requests()) == 3 })
}
