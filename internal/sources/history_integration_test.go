//go:build integration

package sources

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const register = "/api/v1/documents.json"

func registerFeed() any {
	return sourceOf("S03", feedOf("https://www.federalregister.gov"+register, "json"))
}

func documents(next string, ids ...string) string {
	return datedDocuments("2026-12-23", next, ids...)
}

func datedDocuments(date, next string, ids ...string) string {
	rows := make([]string, len(ids))
	for i, id := range ids {
		rows[i] = fmt.Sprintf(`{"document_number":%q,"title":"Document %s","abstract":"Text %s","html_url":"https://e.org/%s","publication_date":%q}`,
			id, id, id, id, date)
	}
	link := "null"
	if next != "" {
		link = `"https://www.federalregister.gov` + register + `?page=` + next + `"`
	}
	return `{"results":[` + strings.Join(rows, ",") + `],"next_page_url":` + link + `}`
}

func paged(pages map[string]http.HandlerFunc) http.HandlerFunc {
	return func(rw http.ResponseWriter, r *http.Request) { pages[r.URL.Query().Get("page")](rw, r) }
}

func TestPort_failed_later_history_page_retains_earlier_items_without_advancing_boundary(t *testing.T) {
	w := newWorld(t, registerFeed())
	w.known()
	w.exec(`UPDATE tank.feeds SET cursor = '{"boundary": "1"}'`)
	pages := map[string]http.HandlerFunc{
		"": answer(documents("2", "6", "5"), "ETag", `"1"`), "2": answer(documents("3", "4", "3")), "3": status(500),
	}
	w.site.on(register, paged(pages))
	w.poll("S03", 0)
	same(t, w.items(), "3 NEW | 4 NEW | 5 NEW | 6 NEW")
	if row := w.feed(0); compact(t, row.Cursor) != `{"boundary":"1"}` || row.RecentReads[0] || w.cards.take() != 4 {
		t.Errorf("%+v", row)
	}
	pages["3"] = answer(documents("4", "2", "1", "0"))
	w.restart()
	w.poll("S03", 0)
	same(t, w.items(), "1 NEW | 2 NEW | 3 NEW | 4 NEW | 5 NEW | 6 NEW")
	same(t, w.state(0), `{"boundary":"6","etag":"\"1\""} ok 0s [false true] error -`)
	if w.cards.take() != 2 {
		t.Error("only the entries of the last page are new")
	}
}

func TestALostBoundaryIsReportedOnceAndOldPagesAreNoNews(t *testing.T) {
	w := newWorld(t, registerFeed())
	w.known()
	w.exec(`UPDATE tank.feeds SET cursor = '{"boundary": "gone"}'`)
	w.site.on(register, paged(map[string]http.HandlerFunc{
		"": answer(documents("2", "6", "5")), "2": answer(datedDocuments("2026-12-10", "3", "4")), "3": answer(documents("", "3")),
	}))
	w.poll("S03", 0)
	same(t, w.items(), "3 NEW | 4 BASELINE | 5 NEW | 6 NEW")
	same(t, w.state(0), `{"boundary":"6"} ok 0s [true] error `+boundaryLost)
	if lines := w.logs.take("boundary_lost=true"); len(lines) != 1 {
		t.Error(lines)
	}
	w.poll("S03", 0)
	same(t, w.state(0), `{"boundary":"6"} ok 0s [true true] error -`)
}

func TestALostBoundaryIsReplacedAlthoughAnEntryIsBroken(t *testing.T) {
	w := newWorld(t, registerFeed())
	w.known()
	w.exec(`UPDATE tank.feeds SET cursor = '{"boundary": "gone"}'`)
	broken := strings.Replace(documents("", "3", "x"), `"document_number":"x"`, `"document_number":null`, 1)
	w.site.on(register, paged(map[string]http.HandlerFunc{
		"": answer(documents("2", "5", "4"), "ETag", `"1"`), "2": answer(broken),
	}))
	w.poll("S03", 0)
	same(t, w.items(), "3 NEW | 4 NEW | 5 NEW")
	same(t, compact(t, w.feed(0).Cursor), `{"boundary":"5"}`)
	if failure := *w.feed(0).LastError; !strings.HasPrefix(failure, boundaryLost+"; "+invalidEntry) {
		t.Error(failure)
	}
	w.site.calls()
	w.poll("S03", 0)
	same(t, w.site.calls(), register)
	same(t, w.state(0), `{"boundary":"5","etag":"\"1\""} ok 0s [true true] error -`)
}

func TestARepeatedHistoryPageFailsTheRead(t *testing.T) {
	w := newWorld(t, registerFeed())
	w.known()
	w.exec(`UPDATE tank.feeds SET cursor = '{"boundary": "gone"}'`)
	w.site.on(register, answer(documents("2", "6")))
	w.poll("S03", 0)
	same(t, *w.feed(0).LastError, "S03 pagination repeated a page before discovery checkpoint")
	w.site.on(register, answer(`{"results":[],"next_page_url":"https://other.org/x"}`))
	w.poll("S03", 0)
	same(t, *w.feed(0).LastError, "Federal Register next_page_url changed publisher")
}

const hub = "/graphql"

func snapshotFeed() any {
	return sourceOf("S24", feedOf("https://hub.snapshot.org"+hub, "graphql", "method", "POST",
		"body", record.Record{"query": `query { proposals(first: 2, orderBy: "created") { id title state } }`}))
}

func proposal(id, state string) string {
	return fmt.Sprintf(`{"id":%q,"title":"Proposal %s","body":"Text %s","state":%q,"start":1792238400,"end":1792324800,"created":1792238400,
		"scores":[1],"scores_total":1,"space":{"id":"x.eth"}}`, id, id, id, state)
}

func proposals(listed ...string) string {
	return `{"data":{"proposals":[` + strings.Join(listed, ",") + `]}}`
}

func TestPort_snapshot_closed_proposal_checked_after_leaving_latest(t *testing.T) {
	w := newWorld(t, snapshotFeed())
	first, second, asked := proposals(proposal("b", "active"), proposal("a", "closed")), "", ""
	later := proposals()
	w.site.on(hub, func(rw http.ResponseWriter, r *http.Request) {
		sent, _ := io.ReadAll(r.Body)
		switch text := string(sent); {
		case strings.Contains(text, "id_in"):
			asked = text
			_, _ = io.WriteString(rw, second)
		case strings.Contains(text, "skip: 2"):
			_, _ = io.WriteString(rw, later)
		default:
			_, _ = io.WriteString(rw, first)
		}
	})
	w.poll("S24", 0)
	same(t, w.list(`SELECT DISTINCT status FROM tank.items`, nil), "BASELINE")
	same(t, compact(t, w.feed(0).Cursor), `{"boundary":"b","pending_proposals":["b"]}`)

	first, second = proposals(proposal("d", "closed"), proposal("c", "active")), proposals(proposal("b", "closed"))
	later = proposals(proposal("b", "closed"), proposal("a", "closed"))
	w.poll("S24", 0)
	if !strings.Contains(asked, `[\"b\"]`) {
		t.Error(asked)
	}
	same(t, compact(t, w.feed(0).Cursor), `{"boundary":"d","pending_proposals":["c"]}`)
	same(t, w.list(`SELECT title || ' ' || status FROM tank.items WHERE status <> 'BASELINE' ORDER BY title`, nil),
		"Proposal b NEW | Proposal c NEW | Proposal d NEW")

	second = proposals()
	first = proposals(proposal("d", "closed"))
	w.poll("S24", 0)
	same(t, compact(t, w.feed(0).Cursor), `{"boundary":"d","pending_proposals":["c"]}`)
	same(t, w.notices.take(), "S24 PENDING_PROPOSAL_UNAVAILABLE c")
	w.poll("S24", 0)
	same(t, w.notices.take(), "")
	same(t, *w.feed(0).LastError, proposalLost)
}

func TestALostProposalDoesNotHoldTheBoundary(t *testing.T) {
	w := newWorld(t, snapshotFeed())
	w.known()
	w.exec(`UPDATE tank.feeds SET cursor = '{"boundary": "b", "pending_proposals": ["p"]}'`)
	newest, asked, returned := []string{"b", "a"}, 0, proposals()
	w.site.on(hub, func(rw http.ResponseWriter, r *http.Request) {
		sent, _ := io.ReadAll(r.Body)
		if strings.Contains(string(sent), "id_in") {
			_, _ = io.WriteString(rw, returned)
			return
		}
		asked++
		skip := 0
		if _, after, found := strings.Cut(string(sent), "skip: "); found {
			_, _ = fmt.Sscan(after, &skip)
		}
		page := []string{}
		for _, id := range newest[min(skip, len(newest)):min(skip+2, len(newest))] {
			page = append(page, strings.Replace(proposal(id, "closed"), `"id":""`, `"id":null`, 1))
		}
		_, _ = io.WriteString(rw, proposals(page...))
	})
	for _, id := range []string{"c", "d", "e", "f"} {
		newest, asked = append([]string{id}, newest...), 0
		w.poll("S24", 0)
		same(t, compact(t, w.feed(0).Cursor), `{"boundary":"`+id+`","pending_proposals":["p"]}`)
		same(t, *w.feed(0).LastError, proposalLost)
		same(t, fmt.Sprint(asked), "1")
	}
	same(t, w.notices.take(), "S24 PENDING_PROPOSAL_UNAVAILABLE p")

	newest = append([]string{"h", "g"}, newest...)
	whole := newest
	newest = append([]string{"h", ""}, newest[2:]...)
	w.poll("S24", 0)
	same(t, compact(t, w.feed(0).Cursor), `{"boundary":"f","pending_proposals":["p"]}`)

	newest, returned = whole, proposals(proposal("p", "closed"))
	w.poll("S24", 0)
	same(t, compact(t, w.feed(0).Cursor), `{"boundary":"h","pending_proposals":[]}`)
	same(t, w.list(`SELECT title FROM tank.items ORDER BY title`, nil),
		"Proposal b | Proposal c | Proposal d | Proposal e | Proposal f | Proposal g | Proposal h | Proposal p")
}

func TestTheOldPagesOfSnapshotStayNews(t *testing.T) {
	w := newWorld(t, snapshotFeed())
	w.known()
	w.exec(`UPDATE tank.feeds SET cursor = '{"boundary": "gone"}'`)
	w.site.on(hub, func(rw http.ResponseWriter, r *http.Request) {
		sent, _ := io.ReadAll(r.Body)
		if strings.Contains(string(sent), "skip: 2") {
			_, _ = io.WriteString(rw, proposals(proposal("a", "closed")))
			return
		}
		_, _ = io.WriteString(rw, proposals(proposal("c", "closed"), proposal("b", "closed")))
	})
	w.poll("S24", 0)
	same(t, w.list(`SELECT title || ' ' || status FROM tank.items ORDER BY title`, nil),
		"Proposal a NEW | Proposal b NEW | Proposal c NEW")
	same(t, *w.feed(0).LastError, boundaryLost)
}

const catalog = "/bapi/composite/v1/public/cms/article/list/query"

func binanceFeed() any {
	return sourceOf("S09", feedOf("https://www.binance.com"+catalog+"?type=1&pageNo=1&pageSize=2", "json"))
}

func notices09(total int, codes ...string) string {
	rows := make([]string, len(codes))
	for i, code := range codes {
		rows[i] = fmt.Sprintf(`{"code":%q,"title":"Notice %s","releaseDate":1798027200000}`, code, code)
	}
	return fmt.Sprintf(`{"success":true,"data":{"catalogs":[{"total":%d,"articles":[%s]}]}}`, total, strings.Join(rows, ","))
}

func TestPort_json_discovery_burst_reads_every_page_until_durable_boundary(t *testing.T) {
	w := newWorld(t, binanceFeed())
	w.known()
	w.exec(`UPDATE tank.feeds SET cursor = '{"boundary": "a"}'`)
	w.site.on(catalog, func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("pageNo") {
		case "1":
			_, _ = io.WriteString(rw, notices09(6, "e", "d"))
		case "2":
			_, _ = io.WriteString(rw, notices09(6, "c", "b"))
		case "3":
			_, _ = io.WriteString(rw, notices09(6, "a", "0"))
		}
	})
	w.poll("S09", 0)
	same(t, w.items(), "a NEW | b NEW | c NEW | d NEW | e NEW")
	same(t, compact(t, w.feed(0).Cursor), `{"boundary":"e"}`)
	if got := len(strings.Fields(w.site.calls())); got != 3 {
		t.Error(got)
	}
	if w.cards.take() != 0 {
		t.Error("an entry without text has no card")
	}
}

func instrumentsFeed() any {
	return sourceOf("S14", feedOf("https://api.bybit.com/v5/market/instruments-info?category=spot&limit=2", "instruments", "venue", "bybit"))
}

func bybit(next string, rows ...string) string {
	listed := make([]string, len(rows))
	for i, row := range rows {
		symbol, state, _ := strings.Cut(row, " ")
		listed[i] = fmt.Sprintf(`{"symbol":"%sUSDT","baseCoin":%q,"quoteCoin":"USDT","status":%q}`, symbol, symbol, state)
	}
	return fmt.Sprintf(`{"retCode":0,"result":{"category":"spot","list":[%s],"nextPageCursor":%q}}`, strings.Join(listed, ","), next)
}

func (w *world) instrumentPages(first, second string) {
	w.site.on("/v5/market/instruments-info", func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("cursor") == "n" {
			_, _ = io.WriteString(rw, second)
			return
		}
		_, _ = io.WriteString(rw, first)
	})
}

func TestPort_instrument_baseline_diff_and_bybit_cursor(t *testing.T) {
	w := newWorld(t, instrumentsFeed())
	w.instrumentPages(bybit("n", "AAA Trading"), bybit("", "BBB Trading"))
	w.poll("S14", 0)
	same(t, w.items(), "")
	version := func() string {
		return w.list(`SELECT cursor::text || pg_column_size(cursor) FROM tank.feeds`, nil)
	}
	stored := version()
	if !strings.Contains(stored, "BBBUSDT") || !strings.Contains(stored, "sha256") {
		t.Fatal(stored)
	}
	w.clock.Advance(time.Minute)
	w.poll("S14", 0)
	same(t, w.items(), "")
	same(t, version(), stored)

	w.instrumentPages(bybit("n", "AAA Trading"), bybit("", "BBB Closed", "CCC Trading"))
	w.cards.refuse(errPlanned)
	w.poll("S14", 0)
	same(t, w.items(), "")
	same(t, version(), stored)
	w.cards.refuse(nil)
	w.restart()
	w.poll("S14", 0)
	changes := w.list(`SELECT title FROM tank.items WHERE status = 'NEW' ORDER BY title`, nil)
	if strings.Count(changes, " | ") != 1 || !strings.Contains(changes, "BBB") || !strings.Contains(changes, "CCC") {
		t.Error(changes)
	}
	w.poll("S14", 0)
	same(t, w.list(`SELECT title FROM tank.items WHERE status = 'NEW' ORDER BY title`, nil), changes)
	if got := w.feed(0).RecentReads; !slices.Equal(got, []bool{true, true, false, true, true}) {
		t.Error(got)
	}
	w.instrumentPages(bybit("n", "AAA Trading"), bybit("n", "BBB Trading"))
	w.poll("S14", 0)
	same(t, *w.feed(0).LastError, "Repeated Bybit instrument cursor")
	if row := w.feed(0); !row.LastOkAt.Equal(testkit.Now().Add(time.Minute)) {
		t.Error(row.LastOkAt)
	}
}

func TestEveryReturnOfAnInstrumentToAnEarlierStateIsNews(t *testing.T) {
	w := newWorld(t, instrumentsFeed())
	state := func(aaa, bbb string) {
		w.instrumentPages(bybit("n", "AAA "+aaa), bybit("", "BBB "+bbb))
		w.clock.Advance(time.Minute)
		w.poll("S14", 0)
	}
	state("Trading", "Trading")
	for range 3 {
		state("Closed", "Trading")
		state("Trading", "Trading")
	}
	same(t, w.list(`SELECT status || ' ' || count(*) FROM tank.items GROUP BY status`, nil), "NEW 6")
	same(t, w.list(`SELECT count(DISTINCT body)::text FROM tank.items`, nil), "2")
	for range 2 {
		state("Closed", "Closed")
		state("Trading", "Trading")
	}
	same(t, w.list(`SELECT status || ' ' || count(*) FROM tank.items GROUP BY status`, nil), "NEW 10")
	same(t, w.list(`SELECT count(*)::text FROM tank.items WHERE external_id ~ '^bybit\|[^|]*\|[A-Za-z]+\|[0-9a-f]{64}$'`, nil), "4")
	state("Trading", "Trading")
	same(t, w.list(`SELECT count(*)::text FROM tank.items`, nil), "10")
}

func TestRepeatedStorageOfOneInstrumentChangeAddsNothing(t *testing.T) {
	w := newWorld(t, instrumentsFeed())
	f := feedAt(w.s, "S14", 0)
	at := w.clock.Now()
	halt := func(at time.Time) int {
		ready, refused := w.s.prepare(f, []entry{{at: at, row: record.Record{
			"external_id": "bybit|spot|AAA|x", "title": "AAA instrument change", "text": "{}",
		}}}, false)
		if len(ready) != 1 || len(refused) != 0 {
			t.Fatal(ready, refused)
		}
		var done stored
		must(t, w.s.Store.InTx(w.ctx(), func(ctx context.Context, tx store.Tx) (err error) {
			done, err = w.s.insert(ctx, tx, f, ready)
			return err
		}))
		return done.inserted
	}
	got := []int{halt(at), halt(at), halt(at.Add(time.Minute)), halt(at.Add(time.Minute)), halt(at.Add(time.Hour))}
	if !slices.Equal(got, []int{1, 0, 1, 0, 1}) {
		t.Fatal(got)
	}
}

func TestPort_paginated_instrument_change_uses_actual_page_time(t *testing.T) {
	w := newWorld(t, instrumentsFeed())
	w.instrumentPages(bybit("n", "AAA Trading"), bybit("", "BBB Trading"))
	w.poll("S14", 0)
	w.site.on("/v5/market/instruments-info", func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("cursor") == "n" {
			w.clock.Advance(7 * time.Second)
			_, _ = io.WriteString(rw, bybit("", "BBB Trading"))
			return
		}
		_, _ = io.WriteString(rw, bybit("n", "AAA Closed"))
	})
	w.poll("S14", 0)
	same(t, w.list(`SELECT (observed_at - @now::timestamptz)::text FROM tank.items`, map[string]any{"now": testkit.Now()}), "00:00:00")
}
