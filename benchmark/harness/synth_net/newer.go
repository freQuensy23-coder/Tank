package main

import (
	"bytes"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/html"
)

const (
	smallBlock = 600
	oneReply   = 2500
	mainShare  = 0.4
)

var (
	besideTheText = regexp.MustCompile(`(?i)(?:^|[\s_-])(?:related|sidebar|side-bar|latest|trending|popular|recommend(?:ed|ations)?|read-?next|more-(?:news|stories|articles|from)|newsletter|ticker|marquee|most-read|price-?bar|market-?bar|breaking)(?:$|[\s_-])`)
	sinceRelease  = regexp.MustCompile(`(?i)^\d+ commits? to .{0,80} since this (?:release|tag)`)
	blocks        = []string{"li", "article", "a", "tr", "section", "div", "p"}
)

// withoutNewer takes out of a page what a site shows beside the text: menus, tickers and lists of the newest stories.
// An old article comes from the real internet of today, and these parts come with the news and prices of today.
func withoutNewer(body []byte, now, today time.Time) []byte {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return body
	}
	whole := len(textOf(root))
	var out []*html.Node
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			if child.Type == html.ElementNode && beside(child, whole, now, today) {
				out = append(out, child)
				continue
			}
			walk(child)
		}
	}
	walk(root)
	if len(out) == 0 {
		return body
	}
	for _, node := range out {
		node.Parent.RemoveChild(node)
	}
	var kept bytes.Buffer
	if html.Render(&kept, root) != nil {
		return body
	}
	return kept.Bytes()
}

func beside(node *html.Node, whole int, now, today time.Time) bool {
	switch node.Data {
	case "aside", "nav", "footer":
		return !holdsTheText(node, whole)
	case "header":
		return !holdsTheText(node, whole) && find(node, "h1") == nil
	}
	if slices.Contains([]string{"body", "main", "html", "head", "script", "style"}, node.Data) {
		return false
	}
	if besideTheText.MatchString(attribute(node, "class")+" "+attribute(node, "id")+" "+attribute(node, "data-testid")) && !holdsTheText(node, whole) {
		return true
	}
	if !slices.Contains(blocks, node.Data) {
		return false
	}
	text := textOf(node)
	if len(text) < smallBlock && sinceRelease.MatchString(text) {
		return true
	}
	if posts := postsLinked(node); len(text) < oneReply && len(posts) > 0 && posts[0].After(now) {
		return true
	}
	if len(text) > smallBlock || float64(len(text)) > mainShare*float64(whole) {
		return false
	}
	newer := func(at time.Time) bool { return at.After(now) && !at.After(endOfDay(today)) }
	if stamp := find(node, "time"); stamp != nil {
		if at, ok := parseMoment(attribute(stamp, "datetime")); ok && newer(at) {
			return true
		}
	}
	return slices.ContainsFunc(daysWritten(text), newer)
}

func holdsTheText(node *html.Node, whole int) bool {
	return float64(len(textOf(node))) > mainShare*float64(whole) || find(node, "h1") != nil
}

func attribute(node *html.Node, name string) string {
	for _, one := range node.Attr {
		if one.Key == name {
			return one.Val
		}
	}
	return ""
}

func find(node *html.Node, name string) *html.Node {
	if node.Type == html.ElementNode && node.Data == name {
		return node
	}
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		if found := find(child, name); found != nil {
			return found
		}
	}
	return nil
}

func textOf(node *html.Node) string {
	var parts []string
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.ElementNode && (node.Data == "script" || node.Data == "style" || node.Data == "noscript") {
			return
		}
		if node.Type == html.TextNode {
			parts = append(parts, strings.Fields(node.Data)...)
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(node)
	return strings.Join(parts, " ")
}

func postsLinked(node *html.Node) []time.Time {
	var posts []time.Time
	if node.Type == html.ElementNode && node.Data == "a" {
		if at, ok := postedAt(attribute(node, "href")); ok {
			posts = append(posts, at)
		}
	}
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		posts = append(posts, postsLinked(child)...)
	}
	return posts
}

var (
	entryOfFeed = regexp.MustCompile(`(?is)<item\b.*?</item>|<entry\b.*?</entry>|<url>.*?</url>`)
	timeOfEntry = regexp.MustCompile(`(?is)<(?:pubDate|published|updated|dc:date|lastmod|news:publication_date)[^>]*>\s*([^<]+?)\s*<`)
	timesOfFeed = []string{time.RFC1123Z, time.RFC1123, "Mon, 2 Jan 2006 15:04:05 -0700", "Mon, 2 Jan 2006 15:04:05 MST", "Mon, 2 Jan 2006 15:04:05 GMT"}
)

func isFeed(contentType string, body []byte) bool {
	head := strings.ToLower(string(body[:min(len(body), 500)]))
	return strings.Contains(contentType, "xml") || strings.Contains(contentType, "rss") || strings.HasPrefix(strings.TrimSpace(head), "<?xml")
}

// feedAsOf takes the later entries out of a feed or a site map; an entry without a time goes too.
func feedAsOf(body []byte, now time.Time) []byte {
	return entryOfFeed.ReplaceAllFunc(body, func(entry []byte) []byte {
		found := timeOfEntry.FindSubmatch(entry)
		if found == nil {
			return nil
		}
		at, ok := latestReading(string(found[1]))
		for _, shape := range timesOfFeed {
			if ok {
				break
			}
			var err error
			at, err = time.Parse(shape, string(found[1]))
			ok = err == nil
		}
		if !ok || at.After(now) {
			return nil
		}
		return entry
	})
}
