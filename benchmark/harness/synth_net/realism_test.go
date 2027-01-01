package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestWrapRealisticHTMLSizesAndProfiles(t *testing.T) {
	pub := time.Date(2026, 12, 31, 17, 30, 0, 0, time.UTC)
	cases := []struct {
		host     string
		path     string
		wantGen  string
		wantType string
	}{
		{"gov.uniswap.org", "/t/fee-controller-review/26945", "Discourse", "DiscussionForumPosting"},
		{"www.coindesk.com", "/markets/2026/12/31/sample-story/", "Next.js", "NewsArticle"},
		{"etherscan.io", "/tx/0xabc", "Explorer", "WebPage"},
		{"x.com", "/Uniswap/status/2006423187492106512", "X", "WebPage"},
	}
	for _, tc := range cases {
		out := wrapRealisticHTML(tc.host, tc.path, "Sample Title", "<p>Real content paragraph.</p>", pub, "", "", "")
		if len(out) < 18000 {
			t.Errorf("%s: wrapped HTML too small (%d bytes)", tc.host, len(out))
		}
		if !strings.Contains(out, tc.wantGen) {
			t.Errorf("%s: missing generator %q", tc.host, tc.wantGen)
		}
		if !strings.Contains(out, tc.wantType) {
			t.Errorf("%s: missing JSON-LD type %q", tc.host, tc.wantType)
		}
		if !strings.Contains(out, "Real content paragraph.") {
			t.Errorf("%s: missing body content", tc.host)
		}
	}
}

func TestPublicRPCAndRateLimitFallbacks(t *testing.T) {
	srv := &Server{}

	rec := httptest.NewRecorder()
	matched, code := srv.tryPublicRPCFallback(rec, "ethereum-rpc.publicnode.com", "/", []byte(`{"jsonrpc":"2.0","id":1,"method":"eth_chainId","params":[]}`))
	if matched == "" || code != 200 || !strings.Contains(rec.Body.String(), `"0x1"`) {
		t.Fatalf("eth_chainId fallback failed: matched=%q code=%d body=%s", matched, code, rec.Body.String())
	}

	rec2 := httptest.NewRecorder()
	matched, code = srv.tryPublicRPCFallback(rec2, "mainnet.base.org", "/", []byte(`{"jsonrpc":"2.0","id":2,"method":"eth_call","params":[]}`))
	if matched == "" || code != http.StatusTooManyRequests || !strings.Contains(rec2.Body.String(), `-32005`) {
		t.Fatalf("eth_call rate-limit fallback failed: matched=%q code=%d body=%s", matched, code, rec2.Body.String())
	}

	rec3 := httptest.NewRecorder()
	matched, code = srv.tryAPIRateLimitFallback(rec3, "api.llama.fi", "/unknown-endpoint")
	if matched == "" || code != http.StatusTooManyRequests {
		t.Fatalf("api.llama.fi rate-limit fallback failed: matched=%q code=%d", matched, code)
	}
}

func TestStaggeredPageTimestampsAndBlockAnchor(t *testing.T) {
	base := time.Date(2027, 1, 1, 4, 33, 0, 0, time.UTC)
	srv := &Server{
		phaseTimes: map[int]time.Time{1: base},
		spec: WorldSpec{
			WebPages: []WebPage{
				{Title: "Etherscan", Body: "Confirmed in block 24,121,044 on Ethereum mainnet."},
			},
		},
	}

	tForum := srv.resolvePageTime("https://gov.aave.com/t/prop-565/1234", "0m", 1)
	tNews := srv.resolvePageTime("https://www.coindesk.com/markets/2027/01/01/aave-prop/", "0m", 1)
	tNews2 := srv.resolvePageTime("https://www.theblock.co/post/31234/aave-prop", "0m", 1)

	if !tForum.Before(tNews) {
		t.Errorf("expected governance forum (%v) to precede breaking news (%v)", tForum, tNews)
	}
	if tNews.Equal(tNews2) {
		t.Errorf("expected distinct staggered timestamps for different news URLs, got %v", tNews)
	}
	if tNews.Equal(base) {
		t.Errorf("expected 0m page not to share exact phaseTime %v", base)
	}

	user, _ := pickDiscourseAuthor("gov.aave.com", "/t/prop-565/1234.json")
	if user == "governance" || user == "" {
		t.Errorf("expected realistic Discourse username, got %q", user)
	}

	rec := httptest.NewRecorder()
	matched, code := srv.tryPublicRPCFallback(rec, "ethereum-rpc.publicnode.com", "/", []byte(`{"jsonrpc":"2.0","id":3,"method":"eth_blockNumber","params":[]}`))
	if matched == "" || code != 200 || !strings.Contains(rec.Body.String(), `"0x1700f8d"`) {
		t.Fatalf("expected scenario-anchored eth_blockNumber (24121044+185 = 0x1700f8d), got code=%d body=%s", code, rec.Body.String())
	}
}
