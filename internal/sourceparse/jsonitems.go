package sourceparse

import (
	"regexp"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

var tradingNotice = regexp.MustCompile(`Bybit is committed to maintaining a secure and reliable trading ` +
	`environment for our community\.[\s\x0b\x1c-\x1f\x{85}\p{Z}]*`)

type itemReader func(a *access, row any) record.Record

func isZeroCode(v any) bool {
	return record.PyStr(v) == "0"
}

func publisherRows(a *access, data any, sourceID string) (rows any, read itemReader) {
	switch sourceID {
	case "S03":
		return a.at(data, "results"), federalRegisterItem
	case "S09":
		return binanceRows(a, data), binanceItem
	case "S10":
		return okxRows(a, data), okxItem
	case "S11":
		if code := a.get(data, "retCode", 0); a.err == nil && !record.Equal(code, 0) {
			a.fail(fault.Value("Bybit API error: %s", record.PyStr(code)))
		}
		return a.at(a.at(data, "result"), "list"), bybitItem
	case "S19":
		return a.at(a.at(a.at(a.at(data, "results"), "response"), "hits"), "hits"), blackRockItem
	case "S24":
		if errors := a.get(data, "errors", nil); record.Truthy(errors) {
			a.fail(fault.Value("Snapshot GraphQL error: %s", record.PyStr(errors)))
		}
		return a.at(a.at(data, "data"), "proposals"), proposalItem
	}
	a.fail(fault.Value("No JSON parser for %s", sourceID))
	return nil, nil
}

func (*Parser) JSONItems(payload []byte, sourceID string) (contracts.Parsed, error) {
	data, err := record.DecodeOrdered(payload)
	if err != nil {
		return contracts.Parsed{}, err
	}
	a := &access{}
	found, read := publisherRows(a, data, sourceID)
	if a.err != nil {
		return contracts.Parsed{}, a.err
	}
	rows, ok := found.([]any)
	if !ok {
		return contracts.Parsed{}, fault.Type("Publisher entry collection is not a list")
	}
	parsed := contracts.Parsed{WireCount: len(rows)}
	for index, row := range rows {
		reader := &access{}
		item := read(reader, row)
		if identity := item["external_id"]; reader.err == nil && !validIdentity(identity) {
			reader.fail(fault.Value("Publisher entry has no valid external identity"))
		}
		switch kind := fault.KindOf(reader.err); {
		case reader.err == nil:
			parsed.Rows = append(parsed.Rows, plainRecord(item))
		case kind == string(attributeError):
			return contracts.Parsed{}, reader.err
		default:
			broken, err := entryError(index, invalidEntry, reader.err.Error(), row)
			if err != nil {
				return contracts.Parsed{}, err
			}
			parsed.Errors = append(parsed.Errors, broken)
		}
	}
	return parsed, nil
}

func validIdentity(identity any) bool {
	text, ok := identity.(string)
	return ok && !blank(text) || isInteger(identity)
}

func federalRegisterItem(a *access, row any) record.Record {
	item := record.Record{"external_id": a.at(row, "document_number"), "title": a.at(row, "title")}
	summary := a.get(row, "abstract", nil)
	if !record.Truthy(summary) {
		summary = a.get(row, "excerpts", "")
	}
	item["text"] = textOf(summary)
	item["url"] = a.at(row, "html_url")
	merge(item, timestampFields(a.get(row, "publication_date", nil), publishedField, false))
	item["document_type"] = a.get(row, "type", nil)
	item["pdf_url"] = a.get(row, "pdf_url", nil)
	item["agencies"] = a.get(row, "agencies", nil)
	return item
}

func binanceRows(a *access, data any) any {
	if a.get(data, "success", nil) == false {
		return a.fail(fault.Value("Binance CMS API returned failure"))
	}
	root := a.at(data, "data")
	rows := append([]any{}, a.items(a.get(root, "articles", []any{}))...)
	for _, catalog := range a.items(a.get(root, "catalogs", []any{})) {
		rows = append(rows, a.items(a.get(catalog, "articles", []any{}))...)
	}
	return rows
}

func binanceItem(a *access, row any) record.Record {
	return merge(record.Record{
		"external_id": a.at(row, "code"),
		"title":       a.at(row, "title"),
		"text":        textOf(a.get(row, "body", "")),
		"url":         a.join("https://www.binance.com/en/support/announcement/", a.at(row, "code")),
	}, timestampFields(a.first(row, "releaseDate", "publishDate"), publishedField, false))
}

func okxRows(a *access, data any) any {
	if code := a.get(data, "code", "0"); a.err == nil && !isZeroCode(code) {
		return a.fail(fault.Value("OKX API error: %s", record.PyStr(code)))
	}
	rows := []any{}
	for _, page := range a.items(a.at(data, "data")) {
		rows = append(rows, a.items(a.get(page, "details", []any{page}))...)
	}
	return rows
}

func okxItem(a *access, row any) record.Record {
	id := a.join(a.at(row, "url"), "|")
	id += record.PyStr(a.at(row, "pTime"))
	item := record.Record{
		"external_id": id, "title": a.at(row, "title"), "text": a.get(row, "title", ""), "url": a.at(row, "url"),
	}
	merge(item, timestampFields(a.at(row, "pTime"), publishedField, false))
	item["announcement_type"] = a.get(row, "annType", nil)
	return merge(item, timestampFields(a.get(row, "businessPTime", nil), "business_published_at", false))
}

func bybitItem(a *access, row any) record.Record {
	item := record.Record{"external_id": a.at(row, "url"), "title": a.at(row, "title")}
	body := pytext.Strip(tradingNotice.ReplaceAllString(textOf(a.get(row, "description", "")), ""))
	item["text"] = body
	if body == "" {
		item["text"] = a.at(row, "title")
	}
	item["url"] = a.at(row, "url")
	merge(item, timestampFields(a.first(row, "publishTime", "dateTimestamp"), publishedField, false))
	item["tags"] = a.get(row, "tags", nil)
	item["announcement_type"] = a.get(row, "type", nil)
	return item
}

func blackRockItem(a *access, hit any) record.Record {
	row := a.at(hit, "_source")
	item := record.Record{"external_id": a.at(row, "url"), "title": a.at(row, "title")}
	content := a.at(row, "contentString")
	text, ok := content.(string)
	if !ok {
		a.fail(fault.Type("expected string or bytes-like object, got '%s'", typeName(content)))
	}
	item["text"] = pytext.CollapseSpace(withoutWord(text, "null"))
	item["url"] = a.at(row, "url")
	return merge(item, timestampFields(a.at(row, "referenceDate"), publishedField, false))
}

func withoutWord(text, word string) string {
	var b strings.Builder
	from := 0
	for {
		found := wordIndex(text, word, from)
		if found < 0 {
			b.WriteString(text[from:])
			return b.String()
		}
		b.WriteString(text[from:found] + " ")
		from = found + len(word)
	}
}

func wordIndex(text, word string, from int) int {
	for {
		found := strings.Index(text[from:], word)
		if found < 0 {
			return -1
		}
		found += from
		if pytext.IsWordBoundary(text, found) && pytext.IsWordBoundary(text, found+len(word)) {
			return found
		}
		from = found + 1
	}
}

func proposalItem(a *access, row any) record.Record {
	id := a.at(row, "id")
	head := a.join(id, "|")
	state := a.at(row, "state")
	item := record.Record{
		"external_id": a.join(head, state), "proposal_id": id, "state": state, "title": a.at(row, "title"),
	}
	head = a.join(a.at(row, "body"), "\nState: ", state, "\nScores: ")
	scores, err := record.Dumps(a.at(row, "scores"), record.Style{ASCII: true, AllowNaN: true})
	if err != nil {
		a.fail(err)
	}
	item["text"] = head + string(scores) + "; total: " + record.PyStr(a.at(row, "scores_total"))
	item["url"] = a.join("https://snapshot.org/#/", a.at(a.at(row, "space"), "id"), "/proposal/", id)
	start := a.at(row, "start")
	merge(item, timestampFields(a.get(row, "created", start), publishedField, false))
	merge(item, timestampFields(a.at(row, "end"), "end", false))
	item["scores"] = a.at(row, "scores")
	item["scores_total"] = a.at(row, "scores_total")
	return item
}
