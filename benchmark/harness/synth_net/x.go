package main

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

const xShell = `<!doctype html><html><head><title>X</title></head><body><noscript>JavaScript is not available.</noscript></body></html>`

//go:embed x_posts.json
var readerData []byte

var (
	readerPosts map[string]struct {
		Status    int
		FetchedAt string `json:"fetched_at"`
		Body      json.RawMessage
	}
	xStatus  = regexp.MustCompile(`^/(?:(?:\w+|i/web)/)?status/(\d{17,20})/?$`)
	xArticle = regexp.MustCompile(`^/i/article/\d{17,20}/?$`)
)

func init() {
	if err := json.Unmarshal(readerData, &readerPosts); err != nil {
		panic(err)
	}
}

func xSite(address *url.URL) string {
	host := strings.TrimSuffix(strings.ToLower(address.Hostname()), ".")
	host = strings.TrimPrefix(strings.TrimPrefix(host, "www."), "mobile.")
	switch host {
	case "x.com", "twitter.com", "api.fxtwitter.com", "fxtwitter.com":
		return host
	}
	return ""
}

func xRecording(address *url.URL, now time.Time) (livePage, []byte, bool) {
	site := xSite(address)
	if site == "" {
		return livePage{}, nil, false
	}
	page := livePage{URL: address.String(), Status: http.StatusOK, ContentType: "text/html; charset=utf-8"}
	if site == "x.com" && xArticle.MatchString(address.Path) {
		return page, []byte(xShell), true
	}
	post := xStatus.FindStringSubmatch(address.Path)
	if at, ok := postedAt(address.Path); post == nil || !ok || at.After(now) {
		page.Status = http.StatusNotFound
		return page, nil, true
	}
	switch site {
	case "x.com":
		return page, []byte(xShell), true
	case "twitter.com", "fxtwitter.com":
		page.Status, page.Location = http.StatusMovedPermanently, "https://x.com"+address.Path
		return page, nil, true
	}
	if entry, ok := readerPosts[post[1]]; ok {
		page.Status, page.FetchedAt, page.ContentType = entry.Status, entry.FetchedAt, "application/json"
		return page, entry.Body, true
	}
	address.Scheme, address.Host, address.Path = "https", site, "/i/status/"+post[1]
	address.RawPath, address.RawQuery = "", ""
	return livePage{}, nil, false
}

func readerPostAsOf(value any, path string, now time.Time) bool {
	result, _ := value.(map[string]any)
	tweet, _ := result["tweet"].(map[string]any)
	post := xStatus.FindStringSubmatch(path)
	if at, _ := stamp(tweet["created_timestamp"]); post == nil || tweet["id"] != post[1] || at.After(now) {
		return false
	}
	keep := func(fields map[string]any, names ...string) {
		for k := range fields {
			if !slices.Contains(names, k) {
				delete(fields, k)
			}
		}
	}
	keep(result, "code", "message", "tweet")
	keep(tweet, "id", "url", "author", "text", "created_at", "created_timestamp", "quote", "article")
	author, _ := tweet["author"].(map[string]any)
	keep(author, "screen_name", "name")
	if quote, ok := tweet["quote"].(map[string]any); ok {
		id, _ := quote["id"].(string)
		if at, known := postedAt("/status/" + id); !known || at.After(now) {
			delete(tweet, "quote")
		} else {
			keep(quote, "id", "url", "author", "text", "created_at")
			who, _ := quote["author"].(map[string]any)
			keep(who, "screen_name", "name")
		}
	}
	if article, ok := tweet["article"].(map[string]any); ok {
		for _, name := range []string{"created_at", "modified_at"} {
			if at, known := stamp(article[name]); !known || at.After(now) {
				delete(tweet, "article")
			}
		}
	}
	return true
}
