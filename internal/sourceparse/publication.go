package sourceparse

import (
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/sourceparse/htmldoc"
)

type publication struct {
	value    any
	basis    string
	conflict bool
}

type linkedData struct {
	found []record.Object
}

func (l *linkedData) visit(value any) (readable bool) {
	if list, ok := value.([]any); ok {
		for _, child := range list {
			if !l.visit(child) {
				return false
			}
		}
		return true
	}
	object, ok := value.(record.Object)
	if !ok {
		return true
	}
	types, declared := object.Get("@type")
	if !declared {
		types = []any{}
	}
	article, ok := isArticle(types)
	if !ok {
		return false
	}
	if date, _ := object.Get("datePublished"); article {
		if _, dated := published(date); dated {
			l.found = append(l.found, object)
		}
	}
	if graph, ok := object.Get("@graph"); ok {
		return l.visit(graph)
	}
	return true
}

func isArticle(types any) (article, readable bool) {
	var names []any
	switch x := types.(type) {
	case string:
		names = []any{x}
	case []any:
		names = x
	case record.Object:
		for _, field := range x {
			names = append(names, field.Key)
		}
	default:
		return false, false
	}
	for _, name := range names {
		switch name.(type) {
		case []any, record.Object:
			return false, false
		}
		switch name {
		case "Article", "NewsArticle", "BlogPosting", "ReportageNewsArticle":
			article = true
		}
	}
	return article, true
}

func distinct(values []any) []any {
	var unique []any
	for _, value := range values {
		known := false
		for _, other := range unique {
			known = known || other == value
		}
		if !known {
			unique = append(unique, value)
		}
	}
	return unique
}

func attributeOf(node *htmldoc.Node, name string) any {
	if value, ok := node.Attribute(name); ok {
		return value
	}
	return nil
}

func linkedDates(doc *htmldoc.Document, title string) []any {
	data := &linkedData{}
	for _, node := range doc.CSS(`script[type="application/ld+json"]`) {
		if value, err := record.DecodeOrdered([]byte(node.Text("", false))); err == nil {
			data.visit(value)
		}
	}
	var matching, all []any
	for _, object := range data.found {
		date, _ := object.Get("datePublished")
		all = append(all, record.PyStr(date))
		headline, _ := object.Get("headline")
		if pytext.CaseFold(textOf(headline)) == pytext.CaseFold(title) {
			matching = append(matching, record.PyStr(date))
		}
	}
	if len(matching) > 0 {
		all = matching
	}
	return distinct(all)
}

func findPublication(doc *htmldoc.Document, body *htmldoc.Node, sourceID, title string) publication {
	dates := linkedDates(doc, title)
	if len(dates) > 1 {
		return publication{conflict: true}
	}
	if len(dates) == 1 {
		return publication{value: dates[0], basis: "ARTICLE_JSON_LD_DATE_PUBLISHED"}
	}
	meta := doc.First(`meta[property="article:published_time"], meta[itemprop="datePublished"]`)
	if meta != nil {
		return publication{value: attributeOf(meta, "content"), basis: "ARTICLE_PUBLICATION_META"}
	}
	switch sourceID {
	case "S08":
		var shown []any
		for _, node := range doc.CSS("main .page-detail-masthead__meta .paragraph-small") {
			shown = append(shown, node.Text("", true))
		}
		if shown = distinct(shown); len(shown) == 1 {
			if date, ok := mastheadDate(record.PyStr(shown[0])); ok {
				return publication{value: date, basis: "DTCC_CALENDAR_MASTHEAD"}
			}
		}
		return publication{}
	case "S18":
		if meta := doc.First(`meta[name="publicationDate"]`); meta != nil {
			return publication{value: attributeOf(meta, "content"), basis: calendarMeta}
		}
		return publication{}
	}
	return timeElement(doc, body, sourceID)
}

func timeElement(doc *htmldoc.Document, body *htmldoc.Node, sourceID string) publication {
	times := doc.CSS("time[datetime]")
	if body != nil {
		times = body.CSS("time[datetime]")
	}
	designated := doc.CSS(`time[itemprop="datePublished"][datetime]`)
	switch sourceID {
	case "S07":
		designated = append(designated, doc.CSS(".field--name-field-news-publication-date time[datetime]")...)
	case "S22":
		designated = append(designated, doc.CSS(`[data-framer-name="Article header"] time[datetime]`)...)
	}
	var declared []any
	for _, node := range designated {
		declared = append(declared, attributeOf(node, "datetime"))
	}
	if declared = distinct(declared); len(declared) == 1 {
		return publication{value: declared[0], basis: "DESIGNATED_PUBLICATION_TIME_ELEMENT"}
	}
	if len(designated) == 0 && len(times) == 1 {
		return publication{value: attributeOf(times[0], "datetime"), basis: "ARTICLE_TIME_ELEMENT"}
	}
	return publication{}
}
