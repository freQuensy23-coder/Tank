package main

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var newsDay = time.Date(2026, 12, 8, 13, 5, 0, 0, time.UTC)

func TestAPageFromTheFutureStaysClosed(t *testing.T) {
	now := time.Date(2026, 10, 29, 11, 0, 28, 0, time.UTC)
	today := time.Date(2026, 12, 25, 18, 0, 0, 0, time.UTC)
	world := &LiveWorld{
		Public: []string{"https://www.checked.com/same-day"},
		Later:  []laterPage{{URL: "https://ir.theice.com/release/", At: "2026-10-29T11:25:00Z"}},
	}
	const page = "text/html; charset=utf-8"
	for name, one := range map[string]struct {
		address, kind, body string
		open                bool
	}{
		"an earlier hour":                  {"https://a.com/story", page, `<meta property="article:published_time" content="2026-10-29T10:59:00Z">`, true},
		"a later hour":                     {"https://a.com/story", page, `<meta property="article:published_time" content="2026-10-29T11:25:00Z">`, false},
		"a later hour in another zone":     {"https://a.com/story", page, `{"datePublished":"2026-10-29T07:25:00-04:00"}`, false},
		"the same day without an hour":     {"https://a.com/story", page, `<meta name="date" content="2026-10-29">`, false},
		"the same day at midnight":         {"https://a.com/story", page, `{"datePublished":"2026-10-29T00:00:00.000Z"}`, false},
		"the day before without an hour":   {"https://a.com/story", page, `<meta name="date" content="2026-10-28">`, true},
		"only the address names the day":   {"https://a.com/2026/10/29/story/", page, ``, false},
		"only the address, a day before":   {"https://a.com/2026/10/28/story/", page, ``, true},
		"only the text names the day":      {"https://ir.theice.com/press/news", page, `<p>ATLANTA, Oct 29, 2026 - ICE today</p>`, false},
		"the text names a later day":       {"https://a.com/blog", page, `<li>December 9, 2026 New</li><li>October 1, 2026 Old</li>`, false},
		"an old text with a new side bar":  {"https://a.com/story", page, `<p>1 October 2026</p>` + strings.Repeat("words ", 800) + `<p>24 December 2026</p>`, true},
		"a plan for the time after today":  {"https://a.com/docs", page, `<p>The launch is planned for January 18, 2027.</p>`, true},
		"nothing about time":               {"https://docs.a.com/fees", page, `<p>The fee is 0.045%.</p>`, true},
		"rewritten weeks later":            {"https://en.wikipedia.org/wiki/ICE", page, `{"datePublished":"2004-05-01T10:00:00Z","dateModified":"2026-12-20T10:00:00Z"}`, false},
		"corrected on the day":             {"https://a.com/story", page, `{"datePublished":"2026-10-29T10:00:00Z","dateModified":"2026-10-29T12:00:00Z"}`, true},
		"checked by the author":            {"https://checked.com/same-day/", page, `<p>Oct 29, 2026</p>`, true},
		"checked, with a tracking mark":    {"https://checked.com/same-day/?trk=post", page, `<p>Oct 29, 2026</p>`, true},
		"known to be later":                {"https://ir.theice.com/release", page, `<p>text</p>`, false},
		"a file without a time":            {"https://a.com/release.pdf", "application/pdf", `%PDF`, false},
		"a profile in a mirror of X":       {"https://nitter.cf/tradexyz?cursor=abc", page, `text`, false},
		"a price page":                     {"https://www.coingecko.com/en/coins/hyperliquid", page, `text`, false},
		"a home page of a later day":       {"https://www.ice.com/index", page, `{"publishDate":1798032955996,"pageTitle":"ICE"}`, false},
		"an episode put out again later":   {"https://www.ice.com/insights/conversations/episode-513", page, `{"publishDate":1797624446805,"pageTitle":"Episode 513"}`, true},
		"holders in an explorer":           {"https://etherscan.io/token/0x57e1", page, `text`, false},
		"a transaction in an explorer":     {"https://etherscan.io/tx/0x57e1", page, `text`, true},
		"an earlier post":                  {"https://x.com/WuBlockchain/status/2115760462856171756", page, ``, true},
		"a later post":                     {"https://x.com/HyperliquidX/status/2115782848192118861", page, ``, false},
		"a later post in another address":  {"https://publish.x.com/oembed?url=https%3A%2F%2Fx.com%2FHyperliquidX%2Fstatus%2F2115782848192118861", "application/json", ``, false},
		"a later post in a mirror":         {"https://nitter.cf/HyperliquidX/status/2115782848192118861", page, ``, false},
		"data are looked at in other ways": {"https://api.a.com/data", "application/json", `[{"published_at":"2026-12-01T10:00:00Z"}]`, true},
	} {
		if why := world.secret(one.address, one.kind, []byte(one.body), now, today); (why == "") != one.open {
			t.Errorf("%s: %q, want open %v", name, why, one.open)
		}
	}
	if at, ok := postedAt("https://x.com/ethena/status/2130287110880120864"); !ok || at.Format("2006-01-02T15:04:05") != "2026-12-08T13:03:20" {
		t.Errorf("post: %v %v", at, ok)
	}
}

func TestAForumLosesItsLaterReplies(t *testing.T) {
	page := `<meta name="generator" content="Discourse 2027"><div id='post_1'>first <meta itemprop='datePublished' content='2026-08-27T13:59:31Z'></div>` +
		`<div id='post_2'>second <time itemprop="datePublished" datetime='2026-08-28T13:59:31Z'></time></div><div id='post_3'>third <time itemprop="datePublished" datetime='2026-12-20T13:59:31Z'></time></div>`
	left := string(threadAsOf([]byte(page), time.Date(2026, 10, 29, 11, 0, 0, 0, time.UTC)))
	if !strings.Contains(left, "first") || !strings.Contains(left, "second") || strings.Contains(left, "third") {
		t.Errorf("left: %s", left)
	}
}

func TestSeriesLoseTheirFuture(t *testing.T) {
	value, _ := readJSON([]byte(`{"total24h":9,"total7d":9,"change_1d":1,"totalDataChart":[[1796515200,1],[1796601600,2],[1796688000,4],[1796774400,8]],"tvl":[{"date":1796688000,"v":1},{"date":1796774400,"v":2}],"ms":[["1796734800000","a"],["1798000000000","b"]],"plain":[1,2]}`))
	document := withoutFuture(value, newsDay, time.Now()).(map[string]any)
	totalsAgain(document)
	got, _ := json.Marshal(document)
	want := `{"ms":[["1796734800000","a"]],"plain":[1,2],"total24h":4,"total7d":7,"totalDataChart":[[1796515200,1],[1796601600,2],[1796688000,4]],"tvl":[{"date":1796688000,"v":1}]}`
	if string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestStatementsFollowTheClockOfTheWorld(t *testing.T) {
	clockShift = time.Until(newsDay)
	defer func() { clockShift = 0 }()
	got := withWorldClock("select now(), now64(3), today() from t where a > now() - interval 1 day and known(1) and snow()")
	if strings.Count(got, "toDateTime('2026-12-08 13:0") != 2 || !strings.Contains(got, "toDateTime64('2026-12-08 13:0") || !strings.Contains(got, "toDate('2026-12-08')") || !strings.Contains(got, "snow()") {
		t.Error(got)
	}
}

func TestSourcesOfThePresentAreAskedAboutTheDayOfTheNews(t *testing.T) {
	for given, want := range map[string]string{
		"https://api.coingecko.com/api/v3/coins/ethena?localization=true":  "/api/v3/coins/ethena/history?date=08-12-2026&localization=false",
		"https://api.coingecko.com/api/v3/simple/price?ids=ethena":         "",
		"https://api.binance.com/api/v3/ticker/price?symbol=ENAUSDT":       "",
		"https://api.binance.com/api/v3/klines?symbol=ENAUSDT&interval=1m": "/api/v3/klines?endTime=1796735100000&interval=1m&symbol=ENAUSDT",
		"https://coins.llama.fi/prices/current/coingecko:ethena":           "/prices/historical/1796735100/coingecko:ethena",
		"https://ethena.fi/blog?page=2":                                    "/blog?page=2",
		"https://www.okx.com/api/v5/market/candles?instId=ENA-USDT":        "/api/v5/market/history-candles?after=1796735100000&instId=ENA-USDT",
	} {
		address, _ := url.Parse(given)
		if ok := asOf(address.Host, address, newsDay); ok != (want != "") || ok && address.RequestURI() != want {
			t.Errorf("%s: got %v %s, want %s", given, ok, address.RequestURI(), want)
		}
	}
}

func TestAQuestionToAChainIsAboutTheDayOfTheNews(t *testing.T) {
	question, ok := chainQuestion("POST", []byte(`{"jsonrpc":"2.0","id":1,"method":"eth_call","params":[{"to":"0x1"},"latest"]}`))
	got, _ := json.Marshal(atBlock(question, 255))
	if !ok || !strings.Contains(string(got), `[{"to":"0x1"},"0xff"]`) {
		t.Error(ok, string(got))
	}
	for host, want := range map[string]string{"ethereum-rpc.publicnode.com": "ethereum", "mainnet.base.org": "base", "api.mainnet-beta.solana.com": "", "rpc.plasma.to": "plasma"} {
		if got := chainOf(host); got != want {
			t.Errorf("%s: %q, want %q", host, got, want)
		}
	}
}

func TestAnUndatedDocumentIsNotTrusted(t *testing.T) {
	for body, want := range map[string]bool{`{"supply":5}`: false, `{"a":[{"date":"2026-12-01"}]}`: true, `{"t":1796515200}`: true,
		`{"category":"Liquid Stables","usdAmount":1300000000}`: false, `[[1796515200,5],[1796601600,6],[1796688000,7]]`: true} {
		if value, _ := readJSON([]byte(body)); dated(value) != want {
			t.Errorf("%s: want %v", body, want)
		}
	}
	if value, _ := readJSON([]byte(`{"timestamp":"2026-12-25T16:00:16Z","x":1}`)); !describesLater(value, newsDay) {
		t.Error("a document of a later day was accepted")
	}
}

func TestTheGuardIsAskedOnceAndOnlyAboutDoubts(t *testing.T) {
	now := time.Date(2026, 10, 29, 11, 0, 0, 0, time.UTC)
	world := &LiveWorld{Public: []string{"https://a.com/checked"}}
	long := strings.Repeat("word ", 100)
	page := func(status int, kind string) livePage { return livePage{Status: status, ContentType: kind} }
	for name, one := range map[string]struct {
		address string
		page    livePage
		body    string
		want    bool
	}{
		"no time at all":     {"https://a.com/docs", page(200, "text/html"), long, true},
		"hours before":       {"https://a.com/x", page(200, "text/html"), `<meta property="article:published_time" content="2026-10-29T09:25:00Z">` + long, true},
		"two days before":    {"https://a.com/an-article", page(200, "text/html"), `<meta property="article:published_time" content="2026-10-27T09:25:00Z">` + long, false},
		"an old home page":   {"https://a.com/", page(200, "text/html"), `{"datePublished":"2024-10-27T09:25:00Z"}` + long, true},
		"an old dashboard":   {"https://a.com/dashboards/backing-assets", page(200, "text/html"), `{"datePublished":"2024-10-27T09:25:00Z"}` + long, true},
		"checked by author":  {"https://a.com/checked", page(200, "text/html"), long, false},
		"nothing to read":    {"https://a.com/x", page(200, "text/html"), `<div id="app"></div>`, false},
		"data":               {"https://a.com/x", page(200, "application/json"), long, false},
		"not found":          {"https://a.com/x", page(404, "text/html"), long, false},
		"too slow to arrive": {"https://a.com/x", page(504, "text/html"), ``, true},
	} {
		if got := world.doubtful(one.address, one.page, []byte(one.body), now); got != one.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	g := newGuard(t.TempDir())
	pages := []guardPage{digest("https://a.com/1", "text/html", []byte("<title>One</title><h1>One</h1> Oct 29, 2026 "+long)), digest("https://a.com/2", "text/html", []byte(long))}
	if pages[0].Title != "One" || !slices.Equal(pages[0].Days, []string{"2026-10-29"}) {
		t.Errorf("digest: %+v", pages[0])
	}
	if got := g.secrets(pages, now, time.Now()); got[0] != notLookedAt || got[1] != notLookedAt {
		t.Errorf("without an answer: %q", got)
	}
	raw, _ := json.Marshal(map[string]any{"pages": []map[string]any{{"key": pages[0].Key, "open": false, "why": "later"}, {"key": pages[1].Key, "open": true}}})
	if err := os.WriteFile(filepath.Join(g.dir, "answer.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := g.secrets(pages, now, time.Now().Add(time.Second)); got[0] != "guard: later" || got[1] != "" {
		t.Errorf("with an answer: %q", got)
	}
}

func TestAnOldArticleComesWithoutTheNewsOfToday(t *testing.T) {
	now := time.Date(2026, 11, 9, 13, 0, 0, 0, time.UTC)
	today := time.Date(2026, 12, 25, 18, 0, 0, 0, time.UTC)
	page := `<html><head><meta property="article:published_time" content="2026-09-18T10:00:00Z"></head><body>
<header>BTCUSD $48,580</header><nav>Menu</nav><main><h1>The year of tests</h1><p>` + strings.Repeat("The exchange tested the chain. ", 40) + `</p>
<ul><li>A plan for March 3, 2027</li><li>Quill is out, December 17, 2026</li><li><a href="/x">New record</a> <time datetime="2026-12-24T17:01:00Z">yesterday</time></li></ul></main>
<div class="related-stories">Clear Street joins</div><aside>AVAX jumps 10%</aside><footer>Imprint</footer></body></html>`
	left := string(withoutNewer([]byte(page), now, today))
	for _, word := range []string{"The year of tests", "tested the chain", "article:published_time", "March 3, 2027"} {
		if !strings.Contains(left, word) {
			t.Errorf("lost: %s", word)
		}
	}
	for _, word := range []string{"BTCUSD", "Quill", "New record", "Clear Street", "AVAX jumps"} {
		if strings.Contains(left, word) {
			t.Errorf("left: %s", word)
		}
	}
}

func TestSeveralQuestionsToAChainGetTheHeadOfTheDay(t *testing.T) {
	question, _ := readJSON([]byte(`[{"id":1,"method":"eth_call"},{"id":2,"method":"eth_blockNumber"}]`))
	got := string(headsAsOf(question, []byte(`[{"id":2,"result":"0x1978baa"},{"id":1,"result":"0x5"}]`), 16))
	if !strings.Contains(got, `"result":"0x10"`) || strings.Contains(got, "0x1978baa") || !strings.Contains(got, `"result":"0x5"`) {
		t.Errorf("got %s", got)
	}
}

func TestAPostInAMirrorComesWithoutLaterReplies(t *testing.T) {
	now := time.Date(2026, 10, 29, 11, 10, 0, 0, time.UTC)
	page := `<html><body><div class="conversation"><div class="main"><a href="/tradexyz/status/2115755854125478285">29 Oct</a> The markets come to the U.S. ` + strings.Repeat("word ", 80) + `</div>
<div class="replies"><div class="item"><a href="/ChangeNOW/status/2115780454221500000">1h</a> Wall Street is now building here. <a href="/tradexyz/status/2115755854125478285">quoted</a></div></div></div></body></html>`
	left := string(withoutNewer([]byte(page), now, time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)))
	if !strings.Contains(left, "come to the U.S.") || strings.Contains(left, "Wall Street is now") {
		t.Errorf("left: %s", left)
	}
}

func TestAFeedEndsAtThePresent(t *testing.T) {
	feed := `<?xml version="1.0"?><rss><channel><title>ICE</title><item><title>old</title><pubDate>Wed, 28 Oct 2026 12:00:00 GMT</pubDate></item>` +
		`<item><title>new</title><pubDate>Fri, 18 Dec 2026 13:45:00 GMT</pubDate></item><item><title>undated</title></item></channel></rss>`
	left := string(feedAsOf([]byte(feed), time.Date(2026, 10, 29, 11, 0, 0, 0, time.UTC)))
	if !strings.Contains(left, "old") || strings.Contains(left, "new") || strings.Contains(left, "undated") || !strings.Contains(left, "<title>ICE") {
		t.Errorf("left: %s", left)
	}
}

func TestWordsOfALaterDayLeaveData(t *testing.T) {
	now := time.Date(2026, 10, 26, 19, 5, 0, 0, time.UTC)
	value, _ := readJSON([]byte(`{"methodology":"70% before 4 November 2026, 100% since then","plan":"starts on January 5, 2031","name":"NEAR"}`))
	left := withoutFuture(value, now, time.Now()).(map[string]any)
	if left["methodology"] != "" || left["name"] != "NEAR" || left["plan"] == "" {
		t.Errorf("left: %v", left)
	}
	status, _ := readJSON([]byte(`{"chain_id":"mainnet","sync_info":{"latest_block_time":"2026-12-25T18:25:42.724383606Z"}}`))
	if !describesLater(status, now) {
		t.Error("a node told the present")
	}
	world := &LiveWorld{Cut: []cutWords{{URL: "gov.near.org/t/", Words: "Status: Final"}}}
	if got := string(world.withoutWords("https://gov.near.org/t/42644.json", []byte("HSP 029 Status: Final text"))); got != "HSP 029  text" {
		t.Errorf("got %q", got)
	}
}

func TestTheBalanceOfTodayStaysClosed(t *testing.T) {
	for text, want := range map[string]bool{
		"https://api.blockcypher.com/v1/btc/main/addrs/bc1qtsua": false, "https://mempool.space/api/address/1abc": false,
		"https://api.blockcypher.com/v1/btc/main/txs/dc8439": true, "https://mempool.space/api/tx/dc8439": true,
	} {
		address, _ := url.Parse(text)
		if got := asOf(address.Host, address, newsDay); got != want {
			t.Errorf("%s: %v", text, got)
		}
	}
}

func TestAFileOnABranchIsTheFileOfTheDay(t *testing.T) {
	pages := newLivePages(t.TempDir())
	const old, later = "d40b4ef1fe482eb6f52b18a38e42360967670649", "5b1383210e22a16a5dae86c705dc45c0f2da2e1d"
	entry := func(commit, at string) string {
		return "<entry><id>tag:github.com,2008:Grit::Commit/" + commit + "</id><updated>" + at + "</updated></entry>"
	}
	for address, feed := range map[string]string{
		"https://github.com/o/r/commits/master/fees/near.ts.atom": entry(later, "2026-12-14T10:14:21Z") + entry(old, "2026-06-06T09:48:59Z"),
		"https://github.com/o/r/commits/HEAD/fees/near.ts.atom":   entry(later, "2026-12-14T10:14:21Z") + entry(old, "2026-06-06T09:48:59Z"),
		"https://github.com/o/r/commits/master/new.ts.atom":       entry(later, "2026-12-14T10:14:21Z"),
	} {
		raw, _ := json.Marshal(livePage{Method: "GET", URL: address, Status: 200, Body: base64.StdEncoding.EncodeToString([]byte(feed))})
		if err := os.WriteFile(filepath.Join(pages.dir, "web", keyOf("GET", address, "")+".json"), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	server := &Server{live: pages}
	for asked, want := range map[string]string{
		"https://raw.githubusercontent.com/o/r/master/fees/near.ts":            "https://raw.githubusercontent.com/o/r/" + old + "/fees/near.ts",
		"https://raw.githubusercontent.com/o/r/refs/heads/master/fees/near.ts": "https://raw.githubusercontent.com/o/r/" + old + "/fees/near.ts",
		"https://github.com/o/r/blob/master/fees/near.ts":                      "https://github.com/o/r/blob/" + old + "/fees/near.ts",
		"https://api.github.com/repos/o/r/contents/fees/near.ts?ref=master":    "https://api.github.com/repos/o/r/contents/fees/near.ts?ref=" + old,
		"https://api.github.com/repos/o/r/contents/fees/near.ts":               "https://api.github.com/repos/o/r/contents/fees/near.ts?ref=" + old,
		"https://raw.githubusercontent.com/o/r/" + old + "/fees/near.ts":       "https://raw.githubusercontent.com/o/r/" + old + "/fees/near.ts",
		"https://github.com/o/r/releases/tag/2.14.0":                           "https://github.com/o/r/releases/tag/2.14.0",
		"https://raw.githubusercontent.com/o/r/master/new.ts":                  "",
	} {
		address, _ := url.Parse(asked)
		open := server.fileOfTheDay(address, newsDay)
		if open != (want != "") || open && address.String() != want {
			t.Errorf("%s: %s, open %v", asked, address, open)
		}
	}
}
