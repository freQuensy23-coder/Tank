//go:build integration

package outbox

import "testing"

func TestASendThatTheDatabaseRefusesToRecordDoesNotBlockItsLane(t *testing.T) {
	w := newWorld(t)
	w.answers(func(_ call, n int) (int, string) {
		if n == 1 {
			return 200, `{"ok":true,"result":{"message_id":0}}`
		}
		return 0, ""
	})
	lost := w.publish("E1", "one")
	next := w.publish("E2", "other")
	w.run()
	w.until(next, "SENT/1")
	same(t, w.status(lost), "FAILED/1/CheckViolation")
	w.eventually(func() bool { return len(w.requests()) == 3 })
}
