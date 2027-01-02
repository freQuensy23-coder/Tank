package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type offline struct{}

func (offline) RoundTrip(*http.Request) (*http.Response, error) { return nil, errors.New("offline") }

func worldAt(t *testing.T, moment string) *Server {
	t.Helper()
	now, err := time.Parse(time.RFC3339, moment)
	if err != nil {
		t.Fatal(err)
	}
	clockShift = time.Until(now)
	t.Cleanup(func() { clockShift = 0 })
	server := &Server{live: newLivePages(t.TempDir())}
	server.spec.Live = &LiveWorld{}
	server.live.client.Transport = offline{}
	return server
}

func answerOf(t *testing.T, server *Server, page livePage, body string) (int, string) {
	t.Helper()
	page.Status, page.Body = http.StatusOK, base64.StdEncoding.EncodeToString([]byte(body))
	raw, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(server.live.dir, "web", keyOf(page.Method, page.URL, "")+".json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	address, err := url.Parse(page.URL)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(page.Method, page.URL, nil)
	req.URL = address
	answer := httptest.NewRecorder()
	server.serveLive(answer, req, address.Host, nil)
	return answer.Code, answer.Body.String()
}

func recorded(t *testing.T, name string) (livePage, string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	var page livePage
	var text struct {
		Body string `json:"body"`
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &text); err != nil {
		t.Fatal(err)
	}
	return page, text.Body
}

func TestARecordedAnswerEndsAtTheMinuteOfTheNews(t *testing.T) {
	for name, one := range map[string]struct {
		file, now   string
		status      int
		stays, gone []string
	}{
		"a feed of Telegram keeps its earlier posts": {
			"telegram_feed.json", "2026-10-29T11:09:00Z", http.StatusOK,
			[]string{"announcements/593", "announcements/600"}, []string{"announcements/601", "announcements/604", "Existing trade[XYZ] HIP-3 markets will remain unchanged"},
		},
		"figures of today are closed though the answer names a day": {
			"morpho_markets.json", "2026-12-07T14:27:00Z", http.StatusForbidden, nil, []string{"supplyAssetsUsd"},
		},
		"a list of topics keeps the old ones without what happened to them later": {
			"morpho_forum.json", "2026-12-07T14:19:00Z", http.StatusOK,
			[]string{`"id":2301`, "User-centric DeFi", "2026-06-08T18:52:01.874Z", `"id":2396`, "2026-09-28T13:02:16.691Z", `"views":788`},
			[]string{"RockawayX", "2026-12-26", `"posts_count":82`, `"views":2315`, "last_poster_username\":\"mat"},
		},
		"an article stays without the cards of later ones": {
			"avalanche_article.json", "2026-11-09T13:12:00Z", http.StatusOK,
			[]string{"Unveils Its Economic Research Agenda", "2026-07-30"}, []string{"Clear Street", "Quill", "12.10.2026", "Court Orders"},
		},
		"a later filing leaves with its whole row": {
			"sec_filings.json", "2026-10-29T11:13:00Z", http.StatusOK,
			[]string{`"acceptanceDateTime":["2026-09-16T20:30:09.000Z","2026-09-09T20:52:19.000Z"]`, `"form":["4","144"]`}, []string{"2026-10-29", "8-K"},
		},
		"an address with the word emissions is cut like any other": {
			"near_topic.json", "2026-10-26T19:08:00Z", http.StatusOK,
			[]string{"HSP-029", "2026-10-07T18:01:29.973Z", `"cooked"`}, []string{"2026-11-19", "2026-11-16", `"like_count":111`, "timeline_lookup"},
		},
	} {
		page, body := recorded(t, one.file)
		status, left := answerOf(t, worldAt(t, one.now), page, body)
		if status != one.status {
			t.Errorf("%s: status %d", name, status)
		}
		for _, word := range one.stays {
			if !strings.Contains(left, word) {
				t.Errorf("%s: lost %s", name, word)
			}
		}
		for _, word := range one.gone {
			if strings.Contains(left, word) {
				t.Errorf("%s: left %s", name, word)
			}
		}
	}
}

func TestAStatusPageThatDidNotOpenIsNotShownInASearch(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "blockdaemon_search.json"))
	if err != nil {
		t.Fatal(err)
	}
	var given struct {
		Result searchResult    `json:"result"`
		Guard  json.RawMessage `json:"guard"`
	}
	if err := json.Unmarshal(raw, &given); err != nil {
		t.Fatal(err)
	}
	server := worldAt(t, "2026-10-26T19:08:00Z")
	if err := os.WriteFile(filepath.Join(server.live.dir, "guard", "answer.json"), given.Guard, 0o600); err != nil {
		t.Fatal(err)
	}
	if kept, sure := server.publicAlready([]searchResult{given.Result}, 10, time.Now().Add(time.Second)); !sure || len(kept) != 0 {
		t.Errorf("sure %v, kept %v", sure, kept)
	}
	for address, open := range map[string]bool{
		"https://status.a.com/": false, "https://status.a.com/history": false, "https://proxy.b.com/?url=https%3A%2F%2Fstatus.a.com%2F": false,
		"https://status.a.com/incidents/x1": true, "https://status.ice.com/insights/conversations/episode-513": true, "https://a.com/status": true,
	} {
		if why := server.spec.Live.secret(address, "text/html", nil, worldNow(), time.Now()); (why == "") != open {
			t.Errorf("%s: %q", address, why)
		}
	}
}

func TestAPageLosesOnlyWhatIsLater(t *testing.T) {
	article := `<html><head><meta property="article:published_time" content="2026-09-18T10:00:00Z">%HEAD%</head><body><main><h1>The year of tests</h1><p>` +
		strings.Repeat("The exchange tested the chain. ", 60) + `</p>%BODY%</main></body></html>`
	const neighbour = `<div><a href="/news/one">First neighbour</a> <a href="/news/two">Second neighbour</a></div>`
	for name, one := range map[string]struct {
		head, body  string
		stays, gone []string
	}{
		"dates with the month first": {"", `<ul><li>12.17.2026 Quill</li><li>12.10.2026 Clear Street</li><li>9.16.2026 Summit</li></ul>`,
			[]string{"Summit"}, []string{"Quill", "Clear Street"}},
		"dates with the day first": {"", `<ul><li>24.12.2026 Bescheid</li><li>12.10.2026 Prospekt</li></ul>`,
			[]string{"Prospekt"}, []string{"Bescheid"}},
		"dates with the year first": {"", `<ul><li>2026.12.25 Newsflash</li><li>2026.10.29 Partnership</li></ul>`,
			[]string{"Partnership"}, []string{"Newsflash"}},
		"a feed with the newest entry first": {"", `<section><time datetime="2026-09-01T10:00:00Z">1 Sep</time></section><section><div><time datetime="2026-12-01T10:00:00Z">1 Dec</time> Polygon ` + strings.Repeat("upgrade ", 90) + `</div><div><time datetime="2026-10-01T10:00:00Z">1 Oct</time> Plasma ` + strings.Repeat("card ", 90) + `</div></section>`,
			[]string{"Plasma"}, []string{"Polygon"}},
		"an hour earlier on the same day": {"", `<div>Review completed 2026-11-09T11:49:32Z</div><div>Review started 2026-11-09T14:10:00Z</div>`,
			[]string{"completed"}, []string{"started"}},
		"words of the day of the news itself": {"", `<p>NEW YORK, Nov. 9, 2026 /PRNewswire/ -- Ava Labs today announced a settlement network.</p><p>Nov 09, 2026, 08:00 ET</p><p>Nov. 10, 2026 Quill</p>`,
			[]string{"Ava Labs today announced", "08:00 ET"}, []string{"Quill"}},
		"a paragraph that links to its source of the same day": {"", `<p>"We see demand," Fisher <a href="https://www.bloomberg.com/news/articles/2026-11-09/cboe-ondo">told Bloomberg</a>.</p>`,
			[]string{"We see demand"}, nil},
		"neighbours under a heading of the site": {"", `<div><h2>You May Also Like</h2>` + neighbour + `</div>`,
			nil, []string{"First neighbour"}},
		"neighbours beside such a heading": {"", `<div><div><p>About the author, who writes about markets.</p></div><div><span>MORE FROM THE AUTHOR</span></div>` + neighbour + `</div>`,
			[]string{"About the author"}, []string{"First neighbour"}},
		"neighbours under a heading of the text": {"", `<div><h2>What the exchange tested</h2>` + neighbour + `</div>`,
			[]string{"First neighbour"}, nil},
		"scripts with later data": {`<script type="application/json">{"title":"tZERO approved","publishedAt":"2026-12-17T14:00:00.000Z"}</script><script src="/app.js"></script>`, "",
			nil, []string{"tZERO approved", "app.js"}},
		"scripts with earlier data": {`<script type="application/json">{"title":"tZERO agrees","publishedAt":"2026-10-17T14:00:00.000Z"}</script>`, "",
			[]string{"tZERO agrees"}, nil},
		"the hidden copy of a forum": {"", `<noscript><table><tr><td>November update</td><td>December 10, 2026</td></tr><tr><td>October update</td><td>October 13, 2026</td></tr></table><aside class="quote">quoted words</aside><div class="crawler-linkback-list"><a href="/t/893">Linked from a new topic</a></div></noscript>`,
			[]string{"October update", "quoted words"}, []string{"November update", "Linked from"}},
	} {
		page := livePage{Method: http.MethodGet, URL: "https://a.com/news/the-year-of-tests", ContentType: "text/html", FetchedAt: "2026-12-26T18:00:00Z"}
		status, left := answerOf(t, worldAt(t, "2026-11-09T13:00:00Z"), page, strings.NewReplacer("%HEAD%", one.head, "%BODY%", one.body).Replace(article))
		if status != http.StatusOK || !strings.Contains(left, "tested the chain") {
			t.Errorf("%s: status %d, the text itself is gone", name, status)
		}
		for _, word := range one.stays {
			if !strings.Contains(left, word) {
				t.Errorf("%s: lost %s", name, word)
			}
		}
		for _, word := range one.gone {
			if strings.Contains(left, word) {
				t.Errorf("%s: left %s", name, word)
			}
		}
	}
}
