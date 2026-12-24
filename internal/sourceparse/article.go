package sourceparse

import (
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/sourceparse/htmldoc"
)

const calendarMeta = "BLACKROCK_CALENDAR_PUBLICATION_META"

type authored struct {
	body, title *htmldoc.Node
	text        *string
}

var singleBodies = map[string]struct{ selector, problem string }{
	"S01": {"main .field--name-body", "SEC release requires one nonempty body field"},
	"S28": {".insight-rich-text.w-richtext", "Anchorage article requires one nonempty authored body"},
	"S15": {"main .ArticleContent", "Uniswap article requires one nonempty authored body"},
	"S22": {`[data-framer-name="Article body"]`, "Paxos article requires one nonempty authored body"},
}

func contentfulText(a *access, node any) string {
	object, ok := node.(record.Object)
	if !ok {
		return ""
	}
	kind := a.get(object, "nodeType", nil)
	if kind == "text" {
		value := a.get(object, "value", "")
		text, ok := value.(string)
		if !ok {
			a.fail(fault.Wrap(attributeError, nil, "'%s' object has no attribute 'strip'", typeName(value)))
		}
		return text
	}
	var parts []string
	for _, child := range a.items(a.get(object, "content", []any{})) {
		if part := contentfulText(a, child); !blank(part) {
			parts = append(parts, part)
		}
	}
	a.hashable(kind)
	joiner := "\n"
	if kind == "paragraph" || kind == "hyperlink" || kind == "list-item" {
		joiner = " "
	}
	return strings.Join(parts, joiner)
}

func filled(node *htmldoc.Node) bool {
	return parseText(node.HTML()) != ""
}

func contentfulArticle(doc *htmldoc.Document, title *htmldoc.Node) (authored, error) {
	data, found, err := embeddedData(doc)
	if err != nil {
		return authored{}, err
	}
	a := &access{}
	empty := record.Object{}
	var entry any = empty
	if found {
		page := a.get(a.get(data, "props", empty), "pageProps", empty)
		if entry = a.get(page, "article", nil); !record.Truthy(entry) {
			entry = empty
		}
	}
	fields := a.get(entry, "fields", empty)
	body := ""
	if content := a.get(fields, "content", nil); record.Truthy(content) {
		body = pytext.CollapseSpace(contentfulText(a, content))
	}
	if a.err != nil {
		return authored{}, a.err
	}
	if body == "" {
		return authored{}, fault.Value("Robinhood article requires its Contentful content")
	}
	if heading := a.get(fields, "title", nil); title == nil && record.Truthy(heading) {
		markup := a.join("<h1>", heading, "</h1>")
		if a.err != nil {
			return authored{}, a.err
		}
		title = htmldoc.ParseString(markup).First("h1")
	}
	return authored{title: title, text: &body}, nil
}

func authoredPart(doc *htmldoc.Document, sourceID string) (authored, error) {
	title := doc.First("h1")
	if single, ok := singleBodies[sourceID]; ok {
		nodes := doc.CSS(single.selector)
		if len(nodes) != 1 || !filled(nodes[0]) {
			return authored{}, fault.Value("%s", single.problem)
		}
		return authored{body: nodes[0], title: title}, nil
	}
	switch sourceID {
	case "S13":
		return contentfulArticle(doc, title)
	case "S08":
		nodes := doc.CSS("main .content-item--richtextblock .rtf")
		blocks := make([]string, len(nodes))
		for i, node := range nodes {
			blocks[i] = node.HTML()
			if !filled(node) || len(node.CSS(".rtf")) > 1 {
				nodes = nil
				break
			}
		}
		if len(nodes) == 0 {
			return authored{}, fault.Value("DTCC release requires nonempty unambiguous authored rich-text blocks")
		}
		joined := htmldoc.ParseString("<div>" + strings.Join(blocks, "\n") + "</div>")
		return authored{body: joined.Body(), title: title}, nil
	case "S07":
		if len(doc.CSS("article.node--type-mega_menu_panel")) == 0 {
			break
		}
		nodes, headings := doc.CSS("main article[about]"), doc.CSS("main .uswds-page-title")
		if len(nodes) != 1 || len(headings) != 1 || !filled(nodes[0]) {
			return authored{}, fault.Value("Treasury release requires one authored article and page title")
		}
		return authored{body: nodes[0], title: headings[0]}, nil
	}
	for _, selector := range []string{"article", "main"} {
		if node := doc.First(selector); node != nil {
			return authored{body: node, title: title}, nil
		}
	}
	return authored{body: doc.Body(), title: title}, nil
}

func (*Parser) Article(payload []byte, sourceID string) (record.Record, error) {
	doc := htmldoc.Parse(payload)
	part, err := authoredPart(doc, sourceID)
	if err != nil {
		return nil, err
	}
	title := ""
	if part.title != nil {
		title = textOf(part.title.Text("", false))
	}
	found := findPublication(doc, part.body, sourceID, title)
	fields := timestampFields(found.value, publishedField, found.basis == calendarMeta)
	row := record.Record{"title": title, "published_at_basis": nil, "published_at_missing_reason": nil}
	switch {
	case part.text != nil:
		row["text"] = *part.text
	case part.body != nil:
		row["text"] = parseText(part.body.HTML())
	default:
		row["text"] = parseText(string([]rune(string(payload))))
	}
	if found.basis != "" {
		row["published_at_basis"] = found.basis
	}
	if fields[publishedField] == nil {
		row["published_at_missing_reason"] = "INCOMPLETE"
		if found.conflict {
			row["published_at_missing_reason"] = "UNVERIFIED_SEMANTICS"
		}
	}
	return merge(row, fields), nil
}
