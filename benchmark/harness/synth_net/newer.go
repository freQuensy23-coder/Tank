package main

import (
	"bytes"
	"regexp"
	"slices"
	"strconv"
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
	besideTheText = regexp.MustCompile(`(?i)(?:^|[\s_-])(?:related|sidebar|side-bar|latest|trending|popular|recommend(?:ed|ations)?|read-?next|more-(?:news|stories|articles|from)|newsletter|ticker|marquee|most-read|price-?bar|market-?bar|breaking|linkback)(?:$|[\s_-])`)
	sinceRelease  = regexp.MustCompile(`(?i)^\d+ commits? to .{0,80} since this (?:release|tag)`)
	blocks        = []string{"li", "article", "a", "tr", "section", "div", "p"}
	listOfToday   = regexp.MustCompile(`(?i)^(?:you (?:may|might) also like|also from this source|(?:more|latest|related|recent|featured) (?:[\w’'&]+ ){0,3}(?:news|newsflashes|articles|stories|posts|releases)|more (?:releases )?from (?:the|this) (?:author|source)|read next|recommended(?: for you)?)\W*$`)
	partOfPost    = regexp.MustCompile(`(?:^|\s)(?:quote|onebox)(?:\s|$)`)
	momentWritten = regexp.MustCompile(`20\d\d-\d\d-\d\d(?:T\d\d:\d\d(?::\d\d(?:\.\d+)?)?(?:Z|[+-]\d\d:?\d\d)?)?`)
)

type sight struct {
	now, today time.Time
	whole      int
	dayFirst   bool
}

func (s sight) newer(at time.Time) bool { return at.After(s.now) && !at.After(endOfDay(s.today)) }

func (s sight) namesNewer(text string) bool {
	return s.namesNewerMoment(text) || s.namesYear(text) && slices.ContainsFunc(daysWrittenAs(text, s.dayFirst), func(day time.Time) bool {
		return day.After(endOfDay(s.now)) && s.newer(day)
	})
}

func (s sight) namesNewerMoment(text string) bool {
	return s.namesYear(text) && slices.ContainsFunc(momentWritten.FindAllString(text, -1), func(found string) bool {
		at, ok := parseMoment(found)
		return ok && s.newer(at)
	})
}

func withoutNewer(body []byte, now, today time.Time) []byte {
	root, err := html.ParseWithOptions(bytes.NewReader(body), html.ParseOptionEnableScripting(false))
	if err != nil {
		return body
	}
	text := textOf(root)
	seen := sight{now: now, today: today, whole: len(text), dayFirst: dayThenMonth.MatchString(text)}
	var out, scripts []*html.Node
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			if child.Type == html.ElementNode && child.Data == "script" {
				scripts = append(scripts, child)
				continue
			}
			if child.Type == html.ElementNode && seen.beside(child) {
				out = append(out, child)
				continue
			}
			walk(child)
		}
	}
	walk(root)
	if slices.ContainsFunc(scripts, seen.tellsLater) {
		out = append(out, scripts...)
	}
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

func (s sight) namesYear(text string) bool {
	for year := s.now.Year(); year <= s.today.Year(); year++ {
		if strings.Contains(text, strconv.Itoa(year)) {
			return true
		}
	}
	return false
}

func (s sight) tellsLater(script *html.Node) bool {
	return script.FirstChild != nil && s.namesNewerMoment(script.FirstChild.Data)
}

func (s sight) beside(node *html.Node) bool {
	if node.Data == "aside" && partOfPost.MatchString(attribute(node, "class")) {
		return false
	}
	switch node.Data {
	case "aside", "nav", "footer":
		return !holdsTheText(node, s.whole)
	case "header":
		return !holdsTheText(node, s.whole) && find(node, "h1") == nil
	}
	if slices.Contains([]string{"body", "main", "html", "head", "style"}, node.Data) {
		return false
	}
	if besideTheText.MatchString(attribute(node, "class")+" "+attribute(node, "id")+" "+attribute(node, "data-testid")) && !holdsTheText(node, s.whole) {
		return true
	}
	if underHeadingOfToday(node) && !holdsTheText(node, s.whole) {
		return true
	}
	if !slices.Contains(blocks, node.Data) {
		return false
	}
	at, stamped := time.Time{}, false
	if stamp := find(node, "time"); stamp != nil {
		at, stamped = parseMoment(attribute(stamp, "datetime"))
	}
	if stamped && s.newer(at) && entryOfList(node) && !s.holdsEarlier(node) {
		return true
	}
	text := textOf(node)
	if len(text) < smallBlock && sinceRelease.MatchString(text) {
		return true
	}
	if posts := postsLinked(node); len(text) < oneReply && len(posts) > 0 && posts[0].After(s.now) {
		return true
	}
	if len(text) > smallBlock || holdsTheText(node, s.whole) {
		return false
	}
	if stamped {
		return s.newer(at)
	}
	return s.namesNewer(text)
}

func (s sight) holdsEarlier(node *html.Node) bool {
	if node.Type == html.ElementNode && node.Data == "time" {
		at, ok := parseMoment(attribute(node, "datetime"))
		return ok && !s.newer(at)
	}
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		if s.holdsEarlier(child) {
			return true
		}
	}
	return false
}

func entryOfList(node *html.Node) bool {
	like := func(other *html.Node) bool {
		return other != nil && other.Data == node.Data && attribute(other, "class") == attribute(node, "class") && find(other, "time") != nil
	}
	for other := node.PrevSibling; other != nil; other = other.PrevSibling {
		if like(other) {
			return true
		}
	}
	for other := node.NextSibling; other != nil; other = other.NextSibling {
		if like(other) {
			return true
		}
	}
	return false
}

func underHeadingOfToday(node *html.Node) bool {
	if !listOfToday.MatchString(firstWords(node)) {
		before := node.PrevSibling
		for before != nil && textOf(before) == "" {
			before = before.PrevSibling
		}
		if before == nil || !listOfToday.MatchString(textOf(before)) {
			return false
		}
	}
	return links(node) >= 2
}

func links(node *html.Node) int {
	count := 0
	if node.Type == html.ElementNode && node.Data == "a" {
		count++
	}
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		count += links(child)
	}
	return count
}

func firstWords(node *html.Node) string {
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == html.TextNode && strings.TrimSpace(child.Data) != "" {
			return textOf(node)
		}
		if child.Type == html.ElementNode && textOf(child) != "" {
			return firstWords(child)
		}
	}
	return ""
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
		if node.Type == html.ElementNode && (node.Data == "script" || node.Data == "style") {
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
