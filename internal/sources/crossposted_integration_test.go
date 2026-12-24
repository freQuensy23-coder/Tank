//go:build integration

package sources

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

func rssItem(id, link, title, text, date string) string {
	if date != "" {
		date = "<pubDate>" + date + "</pubDate>"
	}
	return "<item><guid>" + id + "</guid><link>" + link + "</link><title>" + title + "</title><description>" + text +
		"</description>" + date + "</item>"
}

func rssPage(entries ...string) http.HandlerFunc {
	return answer(`<rss version="2.0"><channel><title>x</title>` + strings.Join(entries, "") + `</channel></rss>`)
}

func TestACrossPostedStoryIsOneItemByItsAddressOrItsDay(t *testing.T) {
	const here = "https://www.bbc.co.uk/news/story/"
	at := testkit.Now().Add(-48 * time.Hour)
	when := func(shift time.Duration) string { return at.Add(shift).UTC().Format(http.TimeFormat) }
	for name, c := range map[string]struct {
		link, title, text, date, want string
	}{
		"an hour later":                 {"https://e.org/a", "Title", "Some text", when(time.Hour), "DUPLICATE"},
		"exactly a day later":           {"https://e.org/a", "Title", "Some text", when(24 * time.Hour), "DUPLICATE"},
		"a day and a second later":      {"https://e.org/a", "Title", "Some text", when(24*time.Hour + time.Second), "NEW"},
		"a day and a second before":     {"https://e.org/a", "Title", "Some text", when(-24*time.Hour - time.Second), "NEW"},
		"no date":                       {"https://e.org/a", "Title", "Some text", "", "DUPLICATE"},
		"the same address with a query": {"https://bbc.co.uk/news/story?from=x#top", "Title", "Some text", when(-240 * time.Hour), "DUPLICATE"},
		"the same address with a port":  {"http://WWW.BBC.co.uk:8080/news/story//", "Title", "Some text", when(-240 * time.Hour), "DUPLICATE"},
		"other spaces":                  {"https://e.org/a", "  Title\n", "Some&#160; text", when(0), "DUPLICATE"},
		"the title ends elsewhere":      {"https://e.org/a", "Title Some", "text", when(0), "DUPLICATE"},
		"other letters":                 {"https://e.org/a", "TITLE", "Some text", when(0), "NEW"},
		"another text at the address":   {here, "Title", "Another text", when(0), "NEW"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, sourceOf("S30", feedOf("https://e.org/one", "rss")), sourceOf("S33", feedOf("https://e.org/two", "rss")))
			w.known()
			w.site.on("/one", rssPage(rssItem("first", here, "Title", "Some text", when(0))))
			w.site.on("/two", rssPage(rssItem("second", c.link, c.title, c.text, c.date)))
			w.read()
			same(t, w.items(), "first NEW | second "+c.want)
		})
	}
}
