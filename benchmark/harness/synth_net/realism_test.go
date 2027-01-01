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
