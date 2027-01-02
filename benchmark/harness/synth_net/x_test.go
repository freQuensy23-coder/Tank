package main

import (
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func caseServer(t *testing.T, name string) *Server {
	t.Helper()
	s, err := newServer(filepath.Join("../../scenarios", name+".json"), "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	s.phase = 1
	if s.spec.Live != nil {
		s.live = worldAt(t, s.spec.Live.Cutoff).live
	}
	return s
}

func openPage(s *Server, address string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, address, nil))
	return w
}

func TestR11ReadsTheWholeArticleOffline(t *testing.T) {
	s := caseServer(t, "real/R11_morpho_business_model")
	post := s.spec.XPosts[0]
	page := openPage(s, post.URL)
	if page.Code != 200 || !strings.Contains(page.Body.String(), "<noscript>") || strings.Contains(page.Body.String(), post.Text) {
		t.Errorf("expected the logged-out X page, got HTTP %d, contains x_posts text: %t", page.Code, strings.Contains(page.Body.String(), post.Text))
	}
	for _, path := range []string{"/i/status/", "/PaulFrambot/status/", "/status/"} {
		checkArticle(t, s, path+post.ID, 27, "b9086b8554dccd66aa2fc51b0b05ba5c700d9ba5828aedba27fe0f814496e098")
	}
}

func checkArticle(t *testing.T, s *Server, path string, count int, digest string) {
	t.Helper()
	page := openPage(s, "https://api.fxtwitter.com"+path)
	var result struct {
		Tweet struct {
			ID      string
			Article struct {
				Content struct{ Blocks []struct{ Text string } }
			}
		}
	}
	if page.Code != 200 || json.Unmarshal(page.Body.Bytes(), &result) != nil || result.Tweet.ID != filepath.Base(path) {
		t.Errorf("%s: no matching post, HTTP %d", path, page.Code)
		return
	}
	var blocks []string
	for _, block := range result.Tweet.Article.Content.Blocks {
		blocks = append(blocks, block.Text)
	}
	if len(blocks) != count || keyOf(blocks...) != digest {
		t.Errorf("%s: article changed, got %d blocks, SHA-256 %s", path, len(blocks), keyOf(blocks...))
	}
	if strings.Contains(page.Body.String(), `"views":`) || strings.Contains(page.Body.String(), `"likes":`) {
		t.Errorf("%s: counters from today", path)
	}
}

func TestOtherArticlesAndQuote(t *testing.T) {
	s := caseServer(t, "real/R05_xpl_membership_buyback")
	checkArticle(t, s, "/i/status/2110717778244018535", 19, "1e9a737a771b6ae4ae455181a8f0e3a3df9f43165dd9ca43a8fafc71dbc9dc42")
	outer := openPage(s, "https://api.fxtwitter.com/i/status/2131095365759754506")
	var post struct {
		Tweet struct {
			Quote struct {
				ID     string
				Author struct {
					Handle string `json:"screen_name"`
				}
			}
		}
	}
	if json.Unmarshal(outer.Body.Bytes(), &post) != nil || post.Tweet.Quote.ID != "2131078799714402596" || post.Tweet.Quote.Author.Handle != "lucidxpl" {
		t.Errorf("lost the reference to lucidxpl, HTTP %d", outer.Code)
	}
	checkArticle(t, caseServer(t, "real/R13_satoshi_wallet_label"), "/i/status/2128864489235685822", 420, "bd06142a23afca8c03c7afdef5bcdba2de06adfd0d8f52b21e05fb7046c83bba")
}

func laterPosts(t *testing.T) map[string]json.RawMessage {
	t.Helper()
	raw, err := os.ReadFile("testdata/r12_later_posts.json")
	if err != nil {
		t.Fatal(err)
	}
	var posts map[string]json.RawMessage
	if err := json.Unmarshal(raw, &posts); err != nil {
		t.Fatal(err)
	}
	return posts
}

func TestR12LaterPostsAreClosedAtEveryAddress(t *testing.T) {
	s := caseServer(t, "real/R12_binance_hack_first_hour")
	posts := laterPosts(t)
	for id, author := range map[string]string{"2115938394903638042": "aave", "2115958049244631357": "heyibinance"} {
		if len(posts[id]) == 0 {
			t.Fatalf("missing recording of %s", id)
		}
		s.spec.XPosts = append(s.spec.XPosts, XPost{ID: id, URL: "https://x.com/" + author + "/status/" + id, Text: "later"})
		for _, host := range []string{"x.com", "api.fxtwitter.com", "fxtwitter.com"} {
			for _, prefix := range []string{"/" + author, "", "/i"} {
				addr := "https://" + host + prefix + "/status/" + id
				page := livePage{Method: http.MethodGet, URL: addr, ContentType: "application/json"}
				if code, _ := answerOf(t, s, page, string(posts[id])); code != 404 {
					t.Errorf("recorded %s: HTTP %d", addr, code)
				}
				if got := openPage(s, addr); got.Code != 404 || strings.Contains(got.Body.String(), id) {
					t.Errorf("%s: HTTP %d", addr, got.Code)
				}
			}
		}
	}
}

func TestReaderProfilesThreadsAndSearchStayClosed(t *testing.T) {
	s := worldAt(t, "2026-10-29T21:50:02Z")
	for _, host := range []string{"api.fxtwitter.com", "fxtwitter.com"} {
		for _, path := range []string{"/aave", "/aave/with_replies", "/aave/status/2115915841195942020/replies", "/search?q=/status/2115915841195942020"} {
			address := "https://" + host + path
			page := livePage{Method: http.MethodGet, URL: address, ContentType: "application/json"}
			if code, _ := answerOf(t, s, page, `{"created_timestamp":1700000000,"text":"today"}`); code != 404 {
				t.Errorf("%s: HTTP %d", address, code)
			}
		}
	}
}

func TestXSearchKeepsPublishedPhotosWithoutReplies(t *testing.T) {
	s := worldAt(t, "2026-10-29T21:50:02Z")
	results := []searchResult{
		{URL: "https://x.com/heyibinance/status/2115915841195942020/photo/1"},
		{URL: "https://x.com/aave/status/2115938394903638042/photo/1"},
		{URL: "https://api.fxtwitter.com/heyibinance/status/2115915841195942020/replies"},
		{URL: "https://api.fxtwitter.com/search?q=/status/2115915841195942020"},
	}
	kept, sure := s.publicAlready(results, len(results), worldNow())
	if !sure || len(kept) != 1 || kept[0] != results[0] {
		t.Errorf("expected only the earlier photo, got %v, sure %v", kept, sure)
	}
}

func TestInventedXPagesStayReadable(t *testing.T) {
	s := caseServer(t, "S08_perp_chase_dont_chase")
	post := s.spec.XPosts[0]
	if page := openPage(s, post.URL); page.Code != 200 || !strings.Contains(html.UnescapeString(page.Body.String()), post.Text) {
		t.Error("lost the invented post")
	}
	s = caseServer(t, "names/N00_invented_mirror")
	for _, p := range s.spec.WebPages {
		if strings.HasPrefix(p.URL, "https://x.com/") {
			if page := openPage(s, p.URL); page.Code != 200 || !strings.Contains(strings.ReplaceAll(html.UnescapeString(page.Body.String()), "<br/>", ""), p.Body) {
				t.Error("lost the invented page")
			}
			return
		}
	}
	t.Fatal("no X page in the case")
}

func TestReaderDropsLaterEditsAndCounters(t *testing.T) {
	s := worldAt(t, "2026-10-15T15:00:00Z")
	stripe := openPage(s, "https://api.fxtwitter.com/i/status/2110717778244018535")
	if stripe.Code != 200 || !strings.Contains(stripe.Body.String(), "StripeCrypto") || strings.Contains(stripe.Body.String(), `"article":`) {
		t.Error("expected the Stripe post without the next day's article revision")
	}
	s = worldAt(t, "2026-10-30T00:05:00Z")
	posts := laterPosts(t)
	for id, post := range posts {
		page := livePage{Method: http.MethodGet, URL: "https://api.fxtwitter.com/i/status/" + id, ContentType: "application/json"}
		code, body := answerOf(t, s, page, string(post))
		if code != 200 || !strings.Contains(body, id) || strings.Contains(body, `"likes":`) || strings.Contains(body, `"views":`) {
			t.Errorf("expected %s without counters once it was public, HTTP %d", id, code)
		}
	}
}

func TestReaderRequiresTheRequestedPost(t *testing.T) {
	s := worldAt(t, "2026-10-29T21:50:02Z")
	page := livePage{Method: http.MethodGet, URL: "https://api.fxtwitter.com/i/status/2115912923432227129", ContentType: "application/json"}
	body := `{"tweet":{"id":"2115912923432227129","created_timestamp":1793307927,"text":"earlier","quote":{"id":"2115938394903638042","text":"later"}}}`
	if code, got := answerOf(t, s, page, body); code != 200 || !strings.Contains(got, "earlier") || strings.Contains(got, "quote") {
		t.Errorf("expected only the earlier post, got %d %s", code, got)
	}
	if code, _ := answerOf(t, s, page, string(laterPosts(t)["2115938394903638042"])); code != 404 {
		t.Errorf("reader returned another post, HTTP %d", code)
	}
}
