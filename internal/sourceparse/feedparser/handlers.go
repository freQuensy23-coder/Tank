package feedparser

import (
	"regexp"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

type (
	startHandler func(p *parser, attrs map[string]string)
	endHandler   func(p *parser)
)

var (
	startHandlers map[string]startHandler
	endHandlers   map[string]endHandler
)

func pushes(name string, text bool) startHandler {
	return func(p *parser, _ map[string]string) { p.push(name, text) }
}

func pushesContent(name, kind string) startHandler {
	return func(p *parser, attrs map[string]string) { p.pushContent(name, attrs, kind, true) }
}

func pops(name string) endHandler {
	return func(p *parser) { p.pop(name) }
}

func popsContent(name string) endHandler {
	return func(p *parser) { p.popContent(name) }
}

func popsDate(name string) endHandler {
	return func(p *parser) {
		p.pop(name)
		p.current().set(name+"_parsed", nil)
	}
}

func init() {
	startHandlers = map[string]startHandler{
		"rss": startRSS, "channel": startChannel, "feed": startFeed, "image": startImage,
		"textinput": startTextInput, "author": startAuthor, "contributor": startContributor,
		"name": pushes("name", false), "width": pushes("width", false), "height": pushes("height", false),
		"url": pushes("href", true), "email": pushes("email", false),
		"subtitle": pushesContent("subtitle", plainType), "rights": pushesContent("rights", plainType),
		"item": startItem, "language": pushes("language", true), "webmaster": pushes("publisher", true),
		"published": pushes("published", true), "updated": pushes("updated", true),
		"created": pushes("created", true), "expirationdate": pushes("expired", true),
		"category": startCategory, "cloud": startCloud, "link": startLink, "guid": startGUID,
		"title": startTitle, "description": startDescription, "abstract": startAbstract,
		"info": pushesContent("info", plainType), "generator": startGenerator, "summary": startSummary,
		"enclosure": startEnclosure, "source": startSource, "content": startContent,
		"body": pushesContent("content", xhtmlType), "content_encoded": startEncodedContent,
		"newlocation": pushes("newlocation", true), "tags": pushes("tags", true),
		"admin_generatoragent": startGeneratorAgent, "admin_errorreportsto": startErrorReports,
		"dcterms_valid": pushes("validity", true), "dc_contributor": startNamedContributor,
		"itunes_owner": startOwner, "itunes_category": startPodcastCategory,
		"itunes_image": startPodcastImage, "media_category": startMediaCategory,
		"media_group":  func(*parser, map[string]string) {},
		"media_rating": startMediaField("rating"), "media_restriction": startMediaField("restriction"),
		"media_license": startMediaField("license"), "media_credit": startMediaCredit,
		"media_content": startMediaContent, "media_thumbnail": startMediaThumbnail,
		"media_player": startMediaPlayer,
	}
	endHandlers = map[string]endHandler{
		"channel": func(p *parser) { p.inFeed = false },
		"image":   func(p *parser) { p.pop("image"); p.inImage = false },
		"textinput": func(p *parser) {
			p.pop("textinput")
			p.inTextInput = false
		},
		"author": endAuthor, "contributor": func(p *parser) { p.pop("contributor"); p.inContributor = false },
		"name": endName, "width": endSize("width"), "height": endSize("height"),
		"url": endURL, "email": endEmail, "subtitle": popsContent("subtitle"), "rights": popsContent("rights"),
		"item": endItem, "language": endLanguage, "webmaster": endWebmaster,
		"published": popsDate("published"), "updated": popsDate("updated"), "created": popsDate("created"),
		"expirationdate": popsDate("expired"), "category": endCategory, "link": pops("link"), "guid": endGUID,
		"title": endTitle, "description": endDescription, "info": popsContent("info"),
		"generator": endGenerator, "summary": endSummary, "source": endSource, "content": endContent,
		"newlocation": endNewLocation, "tags": endTags, "dcterms_valid": endValidity,
		"dc_contributor":  func(p *parser) { endName(p); p.inContributor = false },
		"itunes_owner":    endOwner,
		"itunes_keywords": endKeywords("itunes_keywords", "http://www.itunes.com/"),
		"itunes_block":    endPodcastBlock, "itunes_explicit": endPodcastExplicit,
		"media_keywords": endKeywords("media_keywords", nil), "media_title": endMediaTitle,
		"media_rating": endMediaField("rating"), "media_restriction": endMediaField("restriction"),
		"media_license": endMediaField("license"), "media_credit": endMediaCredit,
		"media_thumbnail": endMediaThumbnail, "media_player": endMediaPlayer,
	}
	for name, original := range map[string]string{
		"managingeditor": "author", "homepage": "url", "uri": "url", "tagline": "subtitle",
		"copyright": "rights", "entry": "item", "issued": "published", "pubdate": "published",
		"modified": "updated", "lastbuilddate": "updated", "keywords": "category", "id": "guid",
		"feedburner_browserfriendly": "info", "xhtml_body": "body", "fullitem": "content_encoded",
		"dc_author": "author", "dc_creator": "author", "dc_date": "updated", "dc_description": "description",
		"dc_language": "language", "dc_publisher": "webmaster", "dc_rights": "rights",
		"dc_subject": "category", "dc_title": "title", "dcterms_created": "created",
		"dcterms_issued": "published", "dcterms_modified": "updated", "itunes_author": "author",
		"itunes_name": "name", "itunes_email": "email", "itunes_subtitle": "subtitle",
		"itunes_summary": "summary", "itunes_link": "itunes_image", "media_title": "title",
		"media_description": "description",
	} {
		startHandlers[name] = startHandlers[original]
		if _, own := endHandlers[name]; !own && endHandlers[original] != nil {
			endHandlers[name] = endHandlers[original]
		}
	}
	for name, original := range map[string]string{
		"feed": "channel", "abstract": "description", "body": "content", "xhtml_body": "content",
		"content_encoded": "content", "fullitem": "content", "itunes_category": "category",
		"media_category": "category",
	} {
		endHandlers[name] = endHandlers[original]
	}
}

func startRSS(p *parser, attrs map[string]string) {
	if strings.HasPrefix(p.version, "rss") {
		return
	}
	switch version := attrs["version"]; version {
	case "0.91":
		p.version = "rss091u"
	case "0.92", "0.93", "0.94":
		p.version = "rss0" + version[2:]
	default:
		p.version = "rss"
		if strings.HasPrefix(version, "2.") {
			p.version = "rss20"
		}
	}
}

func startFeed(p *parser, attrs map[string]string) {
	p.inFeed = true
	if p.version != "" {
		return
	}
	p.version = "atom"
	switch version := attrs["version"]; version {
	case "0.1", "0.2", "0.3":
		p.version = "atom0" + version[2:]
	}
}

func startChannel(p *parser, attrs map[string]string) {
	p.inFeed = true
	p.definitionAttributes(attrs)
}

func (p *parser) definitionAttributes(attrs map[string]string) {
	replaceText := func(text string) { p.elements[len(p.elements)-1].pieces = []string{text} }
	if modified, ok := attrs["lastmod"]; ok {
		p.push("updated", true)
		replaceText(modified)
		endHandlers["updated"](p)
	}
	if uri, ok := attrs["href"]; ok {
		startLink(p, map[string]string{})
		replaceText(uri)
		p.pop("link")
	}
}

func startImage(p *parser, _ map[string]string) {
	target := p.current()
	if !p.inEntry {
		target.setDefault("image", map[string]any{})
	}
	p.inImage = true
	p.titleDepth = -1
	p.push("image", false)
}

func startTextInput(p *parser, _ map[string]string) {
	p.current().setDefault("textinput", map[string]any{})
	p.inTextInput = true
	p.titleDepth = -1
	p.push("textinput", false)
}

func appendTo(target *context, name string, value any) {
	list, ok := target.setDefault(name, []any{}).([]any)
	if !ok {
		raise(attributeError, "'str' object has no attribute 'append'")
	}
	target.set(name, append(list, value))
}

func startAuthor(p *parser, _ map[string]string) {
	p.inAuthor = true
	p.push("author", true)
	appendTo(p.current(), "authors", map[string]any{})
}

func endAuthor(p *parser) {
	p.pop("author")
	p.inAuthor = false
	p.syncAuthor("author")
}

func startContributor(p *parser, _ map[string]string) {
	p.inContributor = true
	appendTo(p.current(), "contributors", map[string]any{})
	p.push("contributor", false)
}

func startNamedContributor(p *parser, _ map[string]string) {
	p.inContributor = true
	appendTo(p.current(), "contributors", map[string]any{})
	p.push("name", false)
}

func optional(value string, ok bool) any {
	if !ok {
		return nil
	}
	return value
}

func endName(p *parser) {
	value := optional(p.pop("name"))
	switch {
	case p.inPublisher:
		p.saveAuthor("name", value, "publisher")
	case p.inAuthor:
		p.saveAuthor("name", value, "author")
	case p.inContributor:
		p.savePerson("contributors", "name", value)
	case p.inTextInput:
		p.current().set("name", value)
	}
}

func endEmail(p *parser) {
	value := optional(p.pop("email"))
	switch {
	case p.inPublisher:
		p.saveAuthor("email", value, "publisher")
	case p.inAuthor:
		p.saveAuthor("email", value, "author")
	case p.inContributor:
		p.savePerson("contributors", "email", value)
	}
}

func endURL(p *parser) {
	value := optional(p.pop("href"))
	if p.inAuthor {
		p.saveAuthor("href", value, "author")
	} else if p.inContributor {
		p.savePerson("contributors", "href", value)
	}
}

func endSize(name string) endHandler {
	return func(p *parser) {
		value := intValue(p.pop(name))
		if p.inImage {
			p.current().set(name, value)
		}
	}
}

func (p *parser) savePerson(list, key string, value any) {
	people, ok := p.current().setDefault(list, []any{map[string]any{}}).([]any)
	if !ok {
		raise(fault.TypeError, "'str' object does not support item assignment")
	}
	if len(people) == 0 {
		raise(indexError, "list index out of range")
	}
	people[len(people)-1].(map[string]any)[key] = value
}

func (p *parser) saveAuthor(key string, value any, role string) {
	detail, ok := p.current().setDefault(role+"_detail", map[string]any{}).(map[string]any)
	if !ok {
		raise(fault.TypeError, "'str' object does not support item assignment")
	}
	detail[key] = value
	p.syncAuthor("author")
	p.savePerson("authors", key, value)
}

var emailForm = regexp.MustCompile(`(([a-zA-Z0-9_\-.+]+)@((\[[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}\.)|` +
	`(([a-zA-Z0-9\-]+\.)+))([a-zA-Z]{2,4}|[0-9]{1,3})(\]?))(\?subject=[^` + spaceClass + `]+)?`)

func (p *parser) syncAuthor(role string) {
	target := p.current()
	detail := map[string]any{}
	if people, ok := target.fields[role+"s"].([]any); ok && len(people) > 0 {
		detail, _ = people[len(people)-1].(map[string]any)
	}
	if len(detail) > 0 {
		name, _ := detail["name"].(string)
		email, _ := detail["email"].(string)
		switch {
		case name != "" && email != "":
			target.set(role, name+" ("+email+")")
		case name != "" || email != "":
			target.set(role, name+email)
		}
		return
	}
	author, _ := target.fields[role].(string)
	if author == "" {
		return
	}
	email := emailForm.FindString(author)
	if email != "" {
		author = strings.ReplaceAll(author, email, "")
		for _, empty := range []string{"()", "<>", "&lt;&gt;"} {
			author = strings.ReplaceAll(author, empty, "")
		}
		author = pytext.Strip(author)
		author = strings.TrimPrefix(author, "(")
		author = pytext.Strip(strings.TrimSuffix(author, ")"))
	}
	if author != "" || email != "" {
		target.setDefault(role+"_detail", detail)
	}
	if author != "" {
		detail["name"] = author
	}
	if email != "" {
		detail["email"] = email
	}
}

func startItem(p *parser, attrs map[string]string) {
	p.entries = append(p.entries, newContext())
	p.push("item", false)
	p.inEntry = true
	p.guidIsLink = false
	p.titleDepth = -1
	if id := p.resourceAttribute(attrs, "about"); id != "" {
		p.current().set("id", id)
	}
	p.definitionAttributes(attrs)
}

func (p *parser) resourceAttribute(attrs map[string]string, name string) string {
	prefix := "rdf"
	if known, ok := p.prefixes[prefix]; ok {
		prefix = known
	}
	return attrs[prefix+":"+name]
}

func endItem(p *parser) {
	p.pop("item")
	p.inEntry = false
	p.hasContent = false
}

func endLanguage(p *parser) {
	p.lang, _ = p.pop("language")
}

func endWebmaster(p *parser) {
	p.pop("publisher")
	p.syncAuthor("publisher")
}

func startCategory(p *parser, attrs map[string]string) {
	p.addTag(optional(first(attrs, "term")), optional(first(attrs, "scheme", "domain")),
		optional(first(attrs, "label")))
	p.push("category", true)
}

func (p *parser) addTag(term, scheme, label any) {
	target := p.current()
	tags, ok := target.setDefault("tags", []any{}).([]any)
	if !ok {
		raise(attributeError, "'str' object has no attribute 'append'")
	}
	empty := func(value any) bool { return value == nil || value == "" }
	if empty(term) && empty(scheme) && empty(label) {
		return
	}
	for _, tag := range tags {
		if known := tag.(map[string]any); known["term"] == term && known["scheme"] == scheme &&
			known["label"] == label {
			return
		}
	}
	target.set("tags", append(tags, map[string]any{"term": term, "scheme": scheme, "label": label}))
}

func endCategory(p *parser) {
	value, _ := p.pop("category")
	if value == "" {
		return
	}
	found, ok := p.current().fields["tags"]
	if !ok {
		raise(fault.KeyError, "'tags'")
	}
	if tags, _ := found.([]any); len(tags) > 0 {
		last := tags[len(tags)-1].(map[string]any)
		if last["term"] == nil || last["term"] == "" {
			last["term"] = value
			return
		}
	}
	p.addTag(value, nil, nil)
}

func startCloud(p *parser, attrs map[string]string) {
	p.current().set("cloud", anyValues(attrs))
}

func enforceHref(attrs map[string]string) {
	if uri, _ := first(attrs, "url", "uri", "href"); uri != "" {
		delete(attrs, "url")
		delete(attrs, "uri")
		attrs["href"] = uri
	}
}

func startLink(p *parser, attrs map[string]string) {
	if _, ok := attrs["rel"]; !ok {
		attrs["rel"] = "alternate"
	}
	if _, ok := attrs["type"]; !ok {
		attrs["type"] = htmlType
		if attrs["rel"] == "self" {
			attrs["type"] = "application/atom+xml"
		}
	}
	target := p.current()
	enforceHref(attrs)
	uri, ok := attrs["href"]
	if ok {
		uri = joinURI(p.base, uri)
		attrs["href"] = uri
	}
	target.setDefault("links", []any{})
	if !p.inEntry || !p.inImage {
		appendTo(target, "links", anyValues(attrs))
	}
	if !ok {
		p.push("link", p.inFeed || p.inEntry || p.inSource)
	} else if attrs["rel"] == "alternate" && isHTML(attrs["type"]) {
		target.set("link", uri)
	}
}

func startGUID(p *parser, attrs map[string]string) {
	permanent, ok := attrs["ispermalink"]
	p.guidIsLink = !ok || permanent == "true"
	p.push("id", true)
}

func endGUID(p *parser) {
	value := optional(p.pop("id"))
	_, linked := p.current().fields["link"]
	p.current().setDefault("guidislink", p.guidIsLink && !linked)
	if p.guidIsLink {
		p.current().setDefault("link", value)
	}
}

func startTitle(p *parser, attrs map[string]string) {
	if p.svg > 0 {
		raise(fault.RecursionError, "maximum recursion depth exceeded")
	}
	p.pushContent("title", attrs, plainType, p.inFeed || p.inEntry || p.inSource)
}

func endTitle(p *parser) {
	if value, _ := p.popContent("title"); value != "" {
		p.titleDepth = p.depth
	}
}

func (p *parser) repeatsSummary() bool {
	_, ok := p.current().fields["summary"]
	return ok && !p.hasContent
}

func (p *parser) startText(attrs map[string]string, kind string) {
	p.pushContent("description", attrs, kind, p.inFeed || p.inEntry || p.inSource)
}

func startDescription(p *parser, attrs map[string]string) {
	if p.repeatsSummary() {
		p.summaryKey = "content"
		startContent(p, attrs)
		return
	}
	p.startText(attrs, htmlType)
}

func startAbstract(p *parser, attrs map[string]string) {
	p.startText(attrs, plainType)
}

func endDescription(p *parser) {
	if p.summaryKey == "content" {
		endContent(p)
	} else {
		p.popContent("description")
	}
	p.summaryKey = ""
}

func startSummary(p *parser, attrs map[string]string) {
	if p.repeatsSummary() {
		p.summaryKey = "content"
		startContent(p, attrs)
		return
	}
	p.summaryKey = "summary"
	p.pushContent("summary", attrs, plainType, true)
}

func endSummary(p *parser) {
	if p.summaryKey == "content" {
		endContent(p)
	} else {
		p.popContent("summary")
	}
	p.summaryKey = ""
}

func startGenerator(p *parser, attrs map[string]string) {
	enforceHref(attrs)
	if uri, ok := attrs["href"]; ok {
		attrs["href"] = joinURI(p.base, uri)
	}
	p.current().set("generator_detail", anyValues(attrs))
	p.push("generator", true)
}

func endGenerator(p *parser) {
	value := optional(p.pop("generator"))
	if detail, ok := p.current().fields["generator_detail"].(map[string]any); ok {
		detail["name"] = value
	}
}

func startGeneratorAgent(p *parser, attrs map[string]string) {
	resource := p.resourceAttribute(attrs, "resource")
	p.push("generator", true)
	p.literal(resource)
	p.pop("generator")
	p.current().set("generator_detail", map[string]any{"href": optional(resource, resource != "")})
}

func startErrorReports(p *parser, attrs map[string]string) {
	p.push("errorreportsto", true)
	p.literal(p.resourceAttribute(attrs, "resource"))
	p.pop("errorreportsto")
}

func startEnclosure(p *parser, attrs map[string]string) {
	enforceHref(attrs)
	attrs["rel"] = "enclosure"
	appendTo(p.current(), "links", anyValues(attrs))
}

func startSource(p *parser, attrs map[string]string) {
	if uri, ok := attrs["url"]; ok {
		p.source.set("href", uri)
	}
	p.push("source", true)
	p.inSource = true
	p.titleDepth = -1
}

func endSource(p *parser) {
	p.inSource = false
	if value, _ := p.pop("source"); value != "" {
		p.source.set("title", value)
	}
	p.current().set("source", p.source.fields)
	p.source = newContext()
}

func startContent(p *parser, attrs map[string]string) {
	p.hasContent = true
	p.pushContent("content", attrs, plainType, true)
	if src := attrs["src"]; src != "" {
		p.content["src"] = src
	}
	p.push("content", true)
}

func startEncodedContent(p *parser, attrs map[string]string) {
	p.hasContent = true
	p.pushContent("content", attrs, htmlType, true)
}

func endContent(p *parser) {
	kind, ok := p.content["type"].(string)
	if !ok {
		raise(attributeError, "'NoneType' object has no attribute 'lower'")
	}
	value := optional(p.popContent("content"))
	if isHTML(kind) || mapContentType(kind) == plainType {
		p.current().setDefault("summary", value)
	}
}

func endNewLocation(p *parser) {
	uri, ok := p.pop("newlocation")
	if !ok && p.current() == p.channel {
		raise(attributeError, "'NoneType' object has no attribute 'strip'")
	}
	if target := p.current(); target == p.channel {
		target.set("newlocation", safeAbsoluteURI(p.base, pytext.Strip(uri)))
	}
}

func endTags(p *parser) {
	for term := range strings.SplitSeq(p.required("tags"), ",") {
		p.addTag(pytext.Strip(term), nil, nil)
	}
}

func (p *parser) required(name string) string {
	value, ok := p.pop(name)
	if !ok {
		raise(attributeError, "'NoneType' object has no attribute 'split'")
	}
	return value
}
