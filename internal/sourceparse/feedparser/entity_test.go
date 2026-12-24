package feedparser

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/record"
)

func TestEntitiesOfAttributesCountTowardsTheAmplificationLimit(t *testing.T) {
	page := func(references int) []byte {
		return fmt.Appendf(nil, `<?xml version="1.0"?><!DOCTYPE rss [<!ENTITY a "%s">]>`+
			`<rss version="2.0"><channel><item><title>x</title><comments url="%s"/></item></channel></rss>`,
			strings.Repeat("A", 100_000), strings.Repeat("&a;", references))
	}
	for references, breached := range map[int]bool{20: false, 200: true} {
		feed, err := Parse(page(references))
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(feed.Problem, "limit on input amplification factor (from DTD and entities) breached"); got != breached {
			t.Errorf("%d references: problem %q", references, feed.Problem)
		}
	}
}

func TestEntitiesAreReadLikeInPython(t *testing.T) {
	for _, c := range []struct {
		document, problem string
		links, titles     []string
	}{
		{`<!DOCTYPE rss [<!ENTITY a "x&a;y">]><rss version="2.0"><channel><item><title>x</title><enclosure url="[&a;]" type="t"/></item></channel></rss>`, `<unknown>:1:124: recursive entity reference`, []string{`[&a;]`}, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY a "x&#38;amp;y">]><rss version="2.0"><channel><item><title>x</title><enclosure url="[&a;]" type="t"/></item></channel></rss>`, ``, []string{`[x&y]`}, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY a "x&zz;y">]><rss version="2.0"><channel><item><title>x</title><enclosure url="[&a;]" type="t"/></item></channel></rss>`, `<unknown>:1:125: undefined entity`, []string{`[&a;]`}, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY a "x&#60;y">]><rss version="2.0"><channel><item><title>x</title><enclosure url="[&a;]" type="t"/></item></channel></rss>`, `<unknown>:1:126: not well-formed (invalid token)`, []string{`[&a;]`}, []string{`x`}},
		{"<!DOCTYPE rss [<!ENTITY a \"x\ty\nz\">]><rss version=\"2.0\"><channel><item><title>x</title><enclosure url=\"[&a;]\" type=\"t\"/></item></channel></rss>", ``, []string{`[x y z]`}, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY a "x&#9;&#13;&#10;y">]><rss version="2.0"><channel><item><title>x</title><enclosure url="[&a;]" type="t"/></item></channel></rss>`, ``, []string{`[x   y]`}, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY a "x&#38;">]><rss version="2.0"><channel><item><title>x</title><enclosure url="[&a;]" type="t"/></item></channel></rss>`, `<unknown>:1:125: not well-formed (invalid token)`, []string{`[&a;]`}, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY a "x&#38; y">]><rss version="2.0"><channel><item><title>x</title><enclosure url="[&a;]" type="t"/></item></channel></rss>`, `<unknown>:1:127: not well-formed (invalid token)`, []string{`[&a;]`}, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY a "x&#38;#0;y">]><rss version="2.0"><channel><item><title>x</title><enclosure url="[&a;]" type="t"/></item></channel></rss>`, `<unknown>:1:129: reference to invalid character number`, []string{`[&a;]`}, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY a "x&#38;#66;y">]><rss version="2.0"><channel><item><title>x</title><enclosure url="[&a;]" type="t"/></item></channel></rss>`, ``, []string{`[xBy]`}, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY a "x&amp;lt;y">]><rss version="2.0"><channel><item><title>x</title><enclosure url="[&a;]" type="t"/></item></channel></rss>`, ``, []string{`[x&lt;y]`}, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY a "x&lt;y">]><rss version="2.0"><channel><item><title>x</title><enclosure url="[&a;]" type="t"/></item></channel></rss>`, ``, []string{`[x<y]`}, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY a "x&#38;lt;y">]><rss version="2.0"><channel><item><title>x</title><enclosure url="[&a;]" type="t"/></item></channel></rss>`, ``, []string{`[x<y]`}, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY a "">]><rss version="2.0"><channel><item><title>x</title><enclosure url="[&a;]" type="t"/></item></channel></rss>`, ``, []string{`[]`}, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY b "BB"><!ENTITY a "x&b;y">]><rss version="2.0"><channel><item><title>x</title><enclosure url="[&a;]" type="t"/></item></channel></rss>`, ``, []string{`[xBBy]`}, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY b "x&a;"><!ENTITY a "&b;">]><rss version="2.0"><channel><item><title>x</title><enclosure url="[&a;]" type="t"/></item></channel></rss>`, `<unknown>:1:140: recursive entity reference`, []string{`[&a;]`}, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY b "B"><!ENTITY a "&b;&b;">]><rss version="2.0"><channel><item><title>x</title><enclosure url="[&a;]" type="t"/></item></channel></rss>`, ``, []string{`[BB]`}, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY a SYSTEM "x.txt">]><rss version="2.0"><channel><item><title>x</title><enclosure url="[&a;]" type="t"/></item></channel></rss>`, `<unknown>:1:148: reference to external entity in attribute`, []string{`[&a;]`}, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY b SYSTEM "x.txt"><!ENTITY a "x&b;y">]><rss version="2.0"><channel><item><title>x</title><enclosure url="[&a;]" type="t"/></item></channel></rss>`, `<unknown>:1:150: reference to external entity in attribute`, []string{`[&a;]`}, []string{`x`}},
		{`<!DOCTYPE rss []><rss version="2.0"><channel><item><title>x</title><enclosure url="[&zz;]" type="t"/></item></channel></rss>`, `<unknown>:1:105: undefined entity`, []string{`[&zz;]`}, []string{`x`}},
		{`<!DOCTYPE rss SYSTEM "x.dtd" []><rss version="2.0"><channel><item><title>x</title><enclosure url="[&zz;]" type="t"/></item></channel></rss>`, ``, []string{`[]`}, []string{`x`}},
		{`<!DOCTYPE rss SYSTEM "x.dtd" [<!ENTITY a "x&zz;y">]><rss version="2.0"><channel><item><title>x</title><enclosure url="[&a;]" type="t"/></item></channel></rss>`, ``, []string{`[xy]`}, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY b "&a;"><!ENTITY a "T">]><rss version="2.0"><channel><item><title>x</title><enclosure url="[&b;]" type="t"/></item></channel></rss>`, ``, []string{`[T]`}, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY b "<enclosure url='&b;'/>">]><rss version="2.0"><channel><item><title>x</title><enclosure url="[&a;]" t&b;</item></channel></rss>`, `<unknown>:1:165: not well-formed (invalid token)`, []string{`[&a;]`}, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY a "A"><!ENTITY b "<enclosure url='&a;' type='t'/>">]><rss version="2.0"><channel><item><title>x</title><enclosure url="[&a;]" t&b;</item></channel></rss>`, `<unknown>:1:189: not well-formed (invalid token)`, []string{`[&a;]`}, []string{`x`}},
		{`<!DOCTYPE rss []><rss version="2.0"><channel><item><title>x</title><enclosure url="[&#0;]" type="t"/></item></channel></rss>`, `<unknown>:1:122: reference to invalid character number`, []string{`[&#0;]`}, []string{`x`}},
		{"<!DOCTYPE rss []><rss version=\"2.0\"><channel><item><title>x</title><enclosure url=\"[a\r\nb]\" type=\"t\"/></item></channel></rss>", ``, []string{`[a b]`}, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY b "<enclosure url='q&#13;&#10;r' type='t'/>">]><rss version="2.0"><channel><item><title>x</title>&b;<title>x</title></item></channel></rss>`, ``, []string{`q  r`}, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY b "<enclosure url='q&#38;#0;r' type='t'/>">]><rss version="2.0"><channel><item><title>x</title>&b;<title>x</title></item></channel></rss>`, `<unknown>:1:157: reference to invalid character number`, nil, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY a "A&#38;b;"><!ENTITY b "<enclosure url='&#38;a;' type='t'/>">]><rss version="2.0"><channel><item><title>x</title>&b;<title>x</title></item></channel></rss>`, `<unknown>:1:176: recursive entity reference`, nil, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY a "A"><!ENTITY b "<enclosure url='&#38;a;' type='t'/>">]><rss version="2.0"><channel><item><title>x</title>&b;<title>x</title></item></channel></rss>`, ``, []string{`A`}, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY a SYSTEM "x.txt">]><rss version="2.0"><channel><item><title>x&a;</title></item></channel></rss>`, ``, nil, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY a PUBLIC "p" "x.txt">]><rss version="2.0"><channel><item><title>x&a;</title></item></channel></rss>`, ``, nil, []string{`x`}},
		{`<!DOCTYPE rss SYSTEM "x.dtd" [<!ENTITY a SYSTEM "x.txt">]><rss version="2.0"><channel><item><title>x&a;</title></item></channel></rss>`, ``, nil, []string{`x`}},
		{`<!DOCTYPE rss SYSTEM "x.dtd" [<!ENTITY a SYSTEM "x.txt">]><rss version="2.0"><channel><item><title>x</title><enclosure url="[&a;]" type="t"/></item></channel></rss>`, `<unknown>:1:163: reference to external entity in attribute`, []string{`[&a;]`}, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY a PUBLIC "p" "x.txt">]><rss version="2.0"><channel><item><title>x</title><enclosure url="[&a;]" type="t"/></item></channel></rss>`, `<unknown>:1:152: reference to external entity in attribute`, []string{`[&a;]`}, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY g SYSTEM "x.gif" NDATA gif>]><rss version="2.0"><channel><item><title>x</title><enclosure url="[&g;]" type="t"/></item></channel></rss>`, `<unknown>:1:158: reference to binary entity`, []string{`[&g;]`}, []string{`x`}},
		{`<!DOCTYPE rss [<!NOTATION gif SYSTEM "g"><!ENTITY g SYSTEM "x.gif" NDATA gif>]><rss version="2.0"><channel><item><title>x&g;</title></item></channel></rss>`, `<unknown>:1:159: reference to binary entity`, nil, []string{`x&g;`}},
		{`<!DOCTYPE rss [<!NOTATION gif SYSTEM "g"><!ENTITY g SYSTEM "x.gif" NDATA gif>]><rss version="2.0"><channel><item><title>x</title><enclosure url="[&g;]" type="t"/></item></channel></rss>`, `<unknown>:1:184: reference to binary entity`, []string{`[&g;]`}, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY a SYSTEM "x.txt"><!ENTITY a "T">]><rss version="2.0"><channel><item><title>x</title><enclosure url="[&a;]" type="t"/></item></channel></rss>`, `<unknown>:1:163: reference to external entity in attribute`, []string{`[&a;]`}, []string{`x`}},
		{`<!DOCTYPE rss [<!ENTITY a "T"><!ENTITY a SYSTEM "x.txt">]><rss version="2.0"><channel><item><title>x</title><enclosure url="[&a;]" type="t"/></item></channel></rss>`, ``, []string{`[T]`}, []string{`x`}},
	} {
		feed, err := Parse([]byte(`<?xml version="1.0"?>` + c.document))
		if err != nil {
			t.Fatal(err)
		}
		var links, titles []string
		for _, entry := range feed.Entries {
			titles = append(titles, entry["title"].(string))
			found, _ := entry["links"].([]any)
			for _, link := range found {
				links = append(links, link.(record.Record)["href"].(string))
			}
		}
		if feed.Problem != c.problem || !slices.Equal(links, c.links) || !slices.Equal(titles, c.titles) {
			t.Errorf("%s:\n got %q %q %q\nwant %q %q %q", c.document, feed.Problem, links, titles, c.problem, c.links, c.titles)
		}
	}
}
