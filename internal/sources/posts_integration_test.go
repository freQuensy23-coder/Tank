//go:build integration

package sources

import (
	"context"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/xsensor"
)

type posts struct {
	scan  contracts.XScan
	err   error
	calls int
	given map[string]string
	asked []string
}

func (p *posts) Posts(_ context.Context, _ string, accounts []string, cursors map[string]string) (contracts.XScan, error) {
	p.calls, p.asked, p.given = p.calls+1, accounts, cursors
	return p.scan, p.err
}

func (*posts) Check(context.Context, bool) ([]record.Record, error) {
	return []record.Record{{"handle": "a", "exists": true}}, nil
}

func social() any {
	return sourceOf("S29", feedOf("https://api.apify.com/v2/actors/a/run-sync", "x", "interval_s", 120))
}

func post(id, account, text string) record.Record {
	return record.Record{
		"external_id": id, "title": text, "text": text, "url": "https://x.com/" + account + "/status/" + id, "author": account,
		"account": account, "published_at": "2026-12-23T12:00:00Z", "published_at_precision": "EXACT",
		xsensor.PayloadKey: record.Record{"raw": "secret"},
	}
}

func (w *world) xposts(p *posts) {
	w.x = p
	w.restart()
}

func TestPort_s29_poll_reports_worker_errors_and_keeps_them_out_of_the_cursor(t *testing.T) {
	w := newWorld(t, social())
	w.known()
	w.exec(`UPDATE tank.feeds SET cursor = '{"accounts": {"alice": "1", "bob": "1"}}'`)
	failure := record.Record{"reason": "X_ACCOUNT_FAILED", "account": "bob", "error": "HTTP 503"}
	w.xposts(&posts{scan: contracts.XScan{
		Rows: []record.Record{post("2", "alice", "A post")}, Cursors: map[string]string{"alice": "2", "bob": "1"},
		Failures: []record.Record{failure}, Reports: []record.Record{failure}, Gaps: []string{"alice"},
	}})
	w.poll("S29", 0)
	if !maps.Equal(w.x.given, map[string]string{"alice": "1", "bob": "1"}) || len(w.x.asked) != len(w.s.handles) {
		t.Error(w.x.given, w.x.asked)
	}
	same(t, w.items(), "2 NEW")
	if item := w.item("2"); item.Meta[xsensor.PayloadKey] != nil || item.Relevance != nil {
		t.Errorf("%+v", item)
	}
	row := w.feed(0)
	same(t, compact(t, row.Cursor), `{"accounts":{"alice":"2","bob":"1"}}`)
	if !row.RecentReads[0] || !strings.Contains(*row.LastError, "X_ACCOUNT_FAILED @bob") {
		t.Errorf("%+v", row)
	}
	same(t, w.notices.take(), "S29 X_ACCOUNT_FAILED")
	if lines := w.logs.take("X history has a gap"); len(lines) != 1 {
		t.Error(lines)
	}
	w.poll("S29", 0)
	same(t, w.notices.take(), "")
}

func TestAGapInTheHistoryOfAnAccountIsShown(t *testing.T) {
	w := newWorld(t, social())
	w.known()
	w.xposts(&posts{scan: contracts.XScan{Cursors: map[string]string{"alice": "2"}, Gaps: []string{"alice", "bob"}}})
	w.poll("S29", 0)
	same(t, w.state(0), `{"accounts":{"alice":"2"}} ok 0s [true] error X_HISTORY_GAP @alice @bob`)
	w.x.scan.Gaps = nil
	w.poll("S29", 0)
	same(t, w.state(0), `{"accounts":{"alice":"2"}} ok 0s [true true] error -`)
}

func TestPort_failed_x_actor_run_is_a_failed_read(t *testing.T) {
	w := newWorld(t, social())
	w.known()
	w.exec(`UPDATE tank.feeds SET cursor = '{"accounts": {"alice": "1"}}'`)
	w.xposts(&posts{scan: contracts.XScan{
		Failed: true, Rows: []record.Record{post("2", "alice", "A post")}, Cursors: map[string]string{"alice": "2"},
	}})
	w.poll("S29", 0)
	same(t, w.items(), "")
	same(t, w.state(0), `{"accounts":{"alice":"1"}} ok -1h0m0s [false] error The X run failed`)
}

func TestPort_failed_x_run_request_is_reported_once_with_its_response(t *testing.T) {
	w := newWorld(t, social())
	w.known()
	w.xposts(&posts{err: &xsensor.RunFailedError{
		Text: "Apify run failed: HTTP 402", Failure: record.Record{"reason": "APIFY_RUN_FAILED", "error": "HTTP 402", "http_status": 402},
	}})
	w.poll("S29", 0)
	w.poll("S29", 0)
	same(t, w.notices.take(), "S29 APIFY_RUN_FAILED")
	same(t, w.state(0), `{} ok -1h0m0s [false false] error Apify run failed: HTTP 402`)
}

type hanging struct {
	posts
	started chan struct{}
}

func (h *hanging) Posts(ctx context.Context, _ string, _ []string, _ map[string]string) (contracts.XScan, error) {
	h.started <- struct{}{}
	<-ctx.Done()
	return contracts.XScan{}, ctx.Err()
}

func TestARestartDuringAPaidRunStartsNoSecondRun(t *testing.T) {
	w := newWorld(t, social())
	h := &hanging{started: make(chan struct{}, 9)}
	w.s.XPosts = h
	w.during(w.s.Run, func() { <-h.started })
	w.restart()
	if w.tick(); w.x.calls != 0 {
		t.Error("a second run")
	}
	w.clock.Advance(2 * time.Minute)
	if w.tick(); w.x.calls != 1 {
		t.Error("no run after the interval")
	}
}

func TestPort_heartbeat_lists_feeds_failing_their_recent_reads(t *testing.T) {
	w := newWorld(t, official(), sourceOf("S06", feedOf("https://e.org/a", "rss"), feedOf("https://e.org/b", "rss")))
	w.site.on("/rss", answer(rss(release("a"))))
	w.read()
	found, err := w.s.Health(w.ctx())
	must(t, err)
	if len(found) != 3 || found[0].Failed != 0 || found[0].Reads != 1 || found[2].Index != 1 || found[2].Failed != 1 ||
		found[2].LastOkAt != nil || !strings.Contains(found[2].LastError, "404") {
		t.Errorf("%+v", found)
	}
}

func TestPort_read_counters_and_failed_read_rate_report(t *testing.T) {
	w := newWorld(t, official(), sourceOf("S06", feedOf("https://e.org/a", "rss")))
	w.site.on("/rss", answer(rss(release("a"))))
	w.read()
	found, err := w.s.ReadReport(w.ctx())
	must(t, err)
	per, _ := found["sources"].(record.Object)
	good, _ := per.Get("S05")
	bad, _ := per.Get("S06")
	written, err := record.Canonical(good)
	must(t, err)
	same(t, written, `{"failed":0,"failed_rate":0.0,"feeds":1,"ok":1,"pass":true,"reads":1}`)
	if row, _ := bad.(record.Object); found["all_pass"] != false || len(row) != 7 {
		t.Error(bad)
	}
}

func TestTheSourceCheckShowsTheSavedState(t *testing.T) {
	w := newWorld(t, official())
	w.site.on("/rss", status(http.StatusNotFound))
	w.read()
	found, err := w.s.Check(w.ctx(), false, true)
	must(t, err)
	if len(found) != 2 || found[0]["source_id"] != "S05" || found[0]["failed_reads"] != 1 || found[0]["ok_reads"] != 0 ||
		found[0]["last_ok_at"] != nil || found[0]["last_poll_at"] == nil || found[0]["last_error"] == nil || found[1]["handle"] != "a" {
		t.Error(found)
	}
}

func TestPort_probe_reads_current_payload_without_ingestion_jobs(t *testing.T) {
	w := newWorld(t, official())
	w.site.on("/rss", answer(rss(release("a"))))
	found, err := w.s.Check(w.ctx(), true, false)
	must(t, err)
	if len(found) != 1 || found[0]["status"] != "PASS" || found[0]["item_count"] != 1 {
		t.Error(found)
	}
	same(t, w.items(), "")
	same(t, w.state(0), `{} ok never [] error -`)
}

func TestPort_recapture_dry_run_then_apply(t *testing.T) {
	w := newWorld(t, official(), sourceOf("S30", feedOf("https://e.org/news", "rss")))
	w.known()
	w.site.on("/rss", answer(rss(news{id: "copy", title: "Release a", text: "Body of a"}, release("a"))))
	w.site.on("/news", answer(rss(news{id: "third", title: "Release a", text: "Body of a"})))
	w.read()
	w.cards.take()
	recapture := func(sourceID string, apply bool, ids ...string) string {
		found, err := w.s.Recapture(w.ctx(), sourceID, ids, apply)
		must(t, err)
		written, err := record.Canonical(found)
		must(t, err)
		return written
	}
	same(t, recapture("S05", false, "copy", "a", "none"),
		`{"apply":false,"items":[{"external_id":"copy","released":false}],"source_id":"S05"}`)
	if w.item("copy").DuplicateOf == nil {
		t.Error("a dry run changes nothing")
	}
	same(t, recapture("S05", true, "copy", "a", "none"),
		`{"apply":true,"items":[{"external_id":"copy","released":true}],"source_id":"S05"}`)
	recapture("S30", true, "third")
	if item := w.item("copy"); item.DuplicateOf != nil || item.Status != "NEW" || *item.Relevance != 1 || w.cards.take() != 2 {
		t.Errorf("%+v", item)
	}
	if item := w.item("third"); item.Relevance != nil {
		t.Error("a filtered source goes to the filter")
	}
	w.poll("S05", 0)
	same(t, w.items(), "a NEW | copy NEW | third NEW")
	if _, err := w.s.Recapture(w.ctx(), "S99", nil, false); err == nil || err.Error() != "Unknown source S99" {
		t.Error(err)
	}
}
