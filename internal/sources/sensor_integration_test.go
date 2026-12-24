//go:build integration

package sources

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/xsensor"
)

func (w *world) actorRun(health, broken, gap, author string, posts ...string) string {
	w.t.Helper()
	listed, accounts, next := []any{}, []any{}, map[string]string{}
	for _, id := range posts {
		listed = append(listed, map[string]any{
			"id": id, "author": author, "text": "Post " + id, "url": "https://x.com/" + author + "/status/" + id,
			"publishedAt": "2026-12-23T12:00:00Z", "referencedPosts": []any{},
		})
		next[strings.ToLower(author)] = id
	}
	for _, name := range w.s.handles {
		state := map[string]any{"handle": name, "status": "ok", "posts": 0, "historyGap": name == gap}
		if name == broken {
			state["status"], state["error"] = "failed", "BLOCKED"
		}
		accounts = append(accounts, state)
	}
	written, err := json.Marshal(map[string]any{"health": health, "posts": listed, "accounts": accounts, "nextCursors": next})
	must(w.t, err)
	return string(written)
}

func TestTheSensorAndThePollTogether(t *testing.T) {
	w := newWorld(t, social())
	w.known()
	const path = "/v2/actors/a/run-sync"
	sensor, err := xsensor.New(xsensor.Deps{Token: "secret-token", Transport: testkit.Transport(t, w.site)})
	must(t, err)
	w.s.XPosts = sensor
	author, broken := w.s.handles[0], w.s.handles[1]
	key := strings.ToLower(author)
	w.exec(`UPDATE tank.feeds SET cursor = jsonb_build_object('accounts', jsonb_build_object($1::text, '9'))`, key)

	w.site.on(path, status(http.StatusPaymentRequired))
	w.poll("S29", 0)
	w.poll("S29", 0)
	same(t, w.notices.take(), "S29 APIFY_RUN_HTTP_ERROR")
	if row := w.feed(0); strings.Contains(*row.LastError, "secret-token") || !strings.Contains(*row.LastError, "402") {
		t.Error(*row.LastError)
	}

	asked := ""
	run := w.actorRun("degraded", broken, author, author, "10", "8")
	w.site.on(path, func(rw http.ResponseWriter, r *http.Request) {
		sent, _ := io.ReadAll(r.Body)
		asked = string(sent)
		_, _ = io.WriteString(rw, run)
	})
	w.poll("S29", 0)
	if !strings.Contains(asked, fmt.Sprintf(`"cursors":{%q:"9"}`, key)) {
		t.Error(asked)
	}
	same(t, w.items(), "10 NEW")
	same(t, w.notices.take(), "S29 BLOCKED")
	same(t, *w.feed(0).LastError, "X_HISTORY_GAP @"+author+"; BLOCKED @"+broken)

	w.site.on(path, status(http.StatusPaymentRequired))
	w.poll("S29", 0)
	same(t, w.notices.take(), "S29 APIFY_RUN_HTTP_ERROR")
	if got := compact(t, w.feed(0).Cursor); !strings.Contains(got, key) {
		t.Error(got)
	}
}
