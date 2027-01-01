package sourceparse

import (
	"encoding/json"
	"html"
	"regexp"
	"strings"
	"time"

	"github.com/dlclark/regexp2"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/sourceparse/htmldoc"
	"github.com/freQuensy23-coder/Tank/internal/sourceparse/pyurl"
)

const nextData = `script#__NEXT_DATA__[type="application/json"]`

var (
	articleSlug = regexp.MustCompile(`^[A-Za-z0-9-]+$`)
	releasePath = regexp.MustCompile(`^/press-releases/\d{4}/[A-Za-z0-9][A-Za-z0-9._~-]*$`)
	fileNames   = regexp.MustCompile(`(?i)\.(?:pdf|docx?|xlsx?|pptx?|zip)$`)
)

func embeddedData(doc *htmldoc.Document) (data any, found bool, err error) {
	script := doc.First(nextData)
	if script == nil {
		return nil, false, nil
	}
	data, err = record.DecodeOrdered([]byte(script.Text("", false)))
	return data, true, err
}

func (*Parser) PublisherCMSEntries(payload []byte) ([]record.Record, error) {
	data, _, err := embeddedData(htmldoc.Parse(payload))
	if err != nil {
		return nil, err
	}
	return cmsEntries(data)
}

func cmsEntries(data any) ([]record.Record, error) {
	entries := []record.Record{}
	a := &access{}
	var visit func(value any)
	visit = func(value any) {
		if list, ok := value.([]any); ok {
			for _, child := range list {
				visit(child)
			}
		}
		object, ok := value.(record.Object)
		if !ok || a.err != nil {
			return
		}
		if fields, ok := a.get(object, "fields", record.Object{}).(record.Object); ok {
			identity := a.get(a.get(object, "sys", record.Object{}), "id", nil)
			if entry := cmsEntry(a, identity, fields); entry != nil {
				entries = append(entries, entry)
			}
		}
		for _, field := range object {
			visit(field.Value)
		}
	}
	visit(data)
	return entries, a.err
}

func cmsEntry(a *access, identity any, fields record.Object) record.Record {
	id, isID := identity.(string)
	slug, _ := a.get(fields, "slug", nil).(string)
	title, _ := a.get(fields, "title", nil).(string)
	content, _ := a.get(fields, "content", nil).(record.Object)
	if a.err != nil || !isID || !articleSlug.MatchString(slug) || blank(title) || len(content) == 0 {
		return nil
	}
	digest, err := record.SHA256(content)
	if err != nil {
		a.fail(err)
		return nil
	}
	return record.Record{"entry_id": id, "slug": slug, "title": title, "content_sha256": digest}
}

type linkFinder struct {
	feedURL, host string
	pattern       *regexp2.Regexp
	whole         bool
	urls          []string
	titles        map[string]string
	dates         map[string]string
}

func newLinkFinder(feed record.Record) (*linkFinder, error) {
	pattern := record.Str(feed, "article_pattern")
	if pattern == "" {
		pattern = record.Str(feed, "pattern")
	}
	if pattern == "" {
		return nil, fault.Value("HTML feed needs article_pattern")
	}
	compiled, err := regexp2.Compile(pattern, regexp2.None)
	if err != nil {
		return nil, fault.Wrap(fault.ValueError, err, "Invalid article_pattern: %s", err)
	}
	f := &linkFinder{
		feedURL: record.Str(feed, "url"), pattern: compiled, whole: strings.HasPrefix(pattern, "http"),
		titles: map[string]string{}, dates: map[string]string{},
	}
	parts, err := pyurl.Split(f.feedURL)
	f.host = parts.Netloc
	return f, err
}

func (f *linkFinder) resolve(raw string, releases bool) (link string, ok bool, err error) {
	link, err = pyurl.Join(f.feedURL, raw)
	if err != nil {
		return "", false, err
	}
	parts, err := pyurl.Split(link)
	if err != nil || parts.Netloc != f.host {
		return "", false, err
	}
	if releases && f.host == "www.dtcc.com" &&
		(!releasePath.MatchString(parts.Path) || fileNames.MatchString(parts.Path)) {
		return "", false, nil
	}
	target := parts.Path
	if f.whole {
		target = link
	}
	ok, err = f.pattern.MatchString(target)
	return link, ok, err
}

func (f *linkFinder) add(link, title string) {
	if _, known := f.titles[link]; !known {
		f.urls = append(f.urls, link)
	}
	f.titles[link] = title
}

func (f *linkFinder) embedded(data any, names []string) error {
	a := &access{}
	var visit func(value any)
	visit = func(value any) {
		if list, ok := value.([]any); ok {
			for _, child := range list {
				visit(child)
			}
		}
		object, _ := value.(record.Object)
		for _, field := range object {
			if a.err != nil {
				return
			}
			if raw, ok := field.Value.(string); ok && position(names, field.Key) >= 0 {
				link, ok, err := f.resolve(raw, false)
				if err != nil {
					a.fail(err)
				} else if ok {
					f.add(link, textOf(a.get(object, "title", "")))
				}
			}
			visit(field.Value)
		}
	}
	visit(data)
	return a.err
}

type aemPageListPayload struct {
	PageList []struct {
		Path  string `json:"path"`
		Title string `json:"title"`
		Date  string `json:"date"`
	} `json:"pageList"`
}

func parseCalendarDate(raw string) string {
	trimmed := strings.TrimSpace(raw)
	for _, layout := range []string{"January 2, 2006", "Jan 2, 2006", "2006-01-02"} {
		if parsed, err := time.Parse(layout, trimmed); err == nil {
			return parsed.Format("2006-01-02")
		}
	}
	return ""
}

func (f *linkFinder) aemPageList(payload []byte, replace []string) error {
	if len(replace) != 2 || replace[0] == "" {
		return fault.Value("aem_pagelist_path_replace needs [from, to]")
	}
	decoded := html.UnescapeString(strings.TrimSpace(string(payload)))
	var parsed aemPageListPayload
	if err := json.Unmarshal([]byte(decoded), &parsed); err != nil {
		return fault.Wrap(fault.ValueError, err, "Invalid AEM pageList JSON")
	}
	for _, item := range parsed.PageList {
		rawPath := strings.TrimSpace(item.Path)
		if rawPath == "" {
			continue
		}
		mapped := strings.Replace(rawPath, replace[0], replace[1], 1)
		if !strings.HasSuffix(mapped, ".html") {
			mapped += ".html"
		}
		link, ok, err := f.resolve(mapped, false)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		f.add(link, textOf(item.Title))
		if isoDate := parseCalendarDate(item.Date); isoDate != "" {
			f.dates[link] = isoDate
		}
	}
	return nil
}

func (*Parser) ArticleLinks(payload []byte, feed record.Record) ([]record.Record, error) {
	finder, err := newLinkFinder(feed)
	if err != nil {
		return nil, err
	}
	if replace := record.Strings(feed, "aem_pagelist_path_replace"); len(replace) > 0 {
		if err := finder.aemPageList(payload, replace); err != nil {
			return nil, err
		}
	} else {
		doc := htmldoc.Parse(payload)
		for _, anchor := range doc.CSS("a[href]") {
			raw, _ := anchor.Attribute("href")
			link, ok, err := finder.resolve(raw, true)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			title := textOf(anchor.Text("", false))
			if title == "" {
				title = finder.titles[link]
			}
			finder.add(link, title)
		}
		names := record.Strings(feed, "embedded_json_fields")
		var data any
		if len(names) > 0 {
			var found bool
			data, found, err = embeddedData(doc)
			if err != nil {
				return nil, err
			}
			if !found {
				return nil, fault.Value("Configured __NEXT_DATA__ article metadata missing")
			}
			if err := finder.embedded(data, names); err != nil {
				return nil, err
			}
		}
		if len(finder.urls) == 0 {
			return nil, fault.Value("No article links matched; possible layout change")
		}
		rows := make([]record.Record, len(finder.urls))
		for i, link := range finder.urls {
			rows[i] = record.Record{
				"external_id": link, "url": link, "title": finder.titles[link], "text": "", "published_at": nil,
			}
		}
		if len(names) > 0 {
			return rows, finder.bind(data, rows)
		}
		return rows, nil
	}
	if len(finder.urls) == 0 {
		return nil, fault.Value("No article links matched; possible layout change")
	}
	rows := make([]record.Record, len(finder.urls))
	for i, link := range finder.urls {
		row := record.Record{
			"external_id": link, "url": link, "title": finder.titles[link], "text": "", "published_at": nil,
		}
		if date := finder.dates[link]; date != "" {
			merge(row, timestampFields(date, publishedField, true))
		}
		rows[i] = row
	}
	return rows, nil
}

func (f *linkFinder) bind(data any, rows []record.Record) error {
	identities, err := cmsEntries(data)
	if err != nil {
		return err
	}
	bound := map[string][]record.Record{}
	a := &access{}
	var visit func(value any)
	visit = func(value any) {
		if list, ok := value.([]any); ok {
			for _, child := range list {
				visit(child)
			}
		}
		object, ok := value.(record.Object)
		if !ok || a.err != nil {
			return
		}
		if link, entry := f.binding(a, object, identities); entry != nil {
			bound[link] = append(bound[link], entry)
		}
		for _, field := range object {
			visit(field.Value)
		}
	}
	visit(data)
	if a.err != nil {
		return a.err
	}
	for _, row := range rows {
		candidates := bound[record.Str(row, "url")]
		if len(candidates) != 1 {
			continue
		}
		base := strings.TrimRight(f.feedURL, "/") + "/"
		link, err := pyurl.Join(base, record.Str(candidates[0], "slug")+"/")
		if err != nil {
			return err
		}
		row["publisher_cms_identity"] = candidates[0]
		row["publisher_cms_slug_url"] = link
	}
	return nil
}

func (f *linkFinder) binding(a *access, object record.Object, identities []record.Record) (string, record.Record) {
	entry, ok := a.get(object, "fields", record.Object{}).(record.Object)
	if !ok {
		return "", nil
	}
	identity := a.get(a.get(object, "sys", record.Object{}), "id", nil)
	if !record.Truthy(identity) {
		return "", nil
	}
	seo, ok := a.get(entry, "seo", record.Object{}).(record.Object)
	if !ok {
		return "", nil
	}
	address := a.get(a.get(seo, "fields", record.Object{}), "canonicalUrl", nil)
	a.hashable(address)
	canonical, _ := address.(string)
	if _, listed := f.titles[canonical]; !listed || a.err != nil {
		return "", nil
	}
	var found record.Record
	for _, candidate := range identities {
		if record.Equal(candidate["entry_id"], identity) {
			if found != nil {
				return "", nil
			}
			found = candidate
		}
	}
	return canonical, found
}
