package feedparser

import (
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

func endValidity(p *parser) {
	for detail := range strings.SplitSeq(p.required("validity"), ";") {
		if key, value, ok := strings.Cut(detail, "="); ok && (key == "start" || key == "end") {
			p.current().set("validity_"+key, value)
			p.current().set("validity_"+key+"_parsed", nil)
		}
	}
}

func endKeywords(name string, scheme any) endHandler {
	return func(p *parser) {
		for term := range strings.SplitSeq(p.required(name), ",") {
			if term = pytext.Strip(term); term != "" {
				p.addTag(term, scheme, nil)
			}
		}
	}
}

func startOwner(p *parser, _ map[string]string) {
	p.inPublisher = true
	p.push("publisher", false)
}

func endOwner(p *parser) {
	p.pop("publisher")
	p.inPublisher = false
	p.syncAuthor("publisher")
}

func startPodcastCategory(p *parser, attrs map[string]string) {
	p.addTag(optional(first(attrs, "text")), "http://www.itunes.com/", nil)
	p.push("category", true)
}

func startPodcastImage(p *parser, attrs map[string]string) {
	p.push("itunes_image", false)
	uri := attrs["href"]
	if uri == "" {
		uri = attrs["url"]
	}
	if uri != "" {
		p.current().set("image", map[string]any{"href": uri})
	}
}

func endPodcastBlock(p *parser) {
	value, _ := p.pop("itunes_block")
	blocked := 0
	if value == "yes" || value == "Yes" {
		blocked = 1
	}
	p.current().set("itunes_block", blocked)
}

func endPodcastExplicit(p *parser) {
	var explicit any
	switch value, _ := p.pop("itunes_explicit"); value {
	case "yes":
		explicit = true
	case "clean":
		explicit = false
	}
	p.current().set("itunes_explicit", explicit)
}

func startMediaCategory(p *parser, attrs map[string]string) {
	if _, ok := attrs["scheme"]; !ok {
		attrs["scheme"] = "http://search.yahoo.com/mrss/category_schema"
	}
	startCategory(p, attrs)
}

func endMediaTitle(p *parser) {
	depth := p.titleDepth
	endTitle(p)
	p.titleDepth = depth
}

func startMediaField(name string) startHandler {
	return func(p *parser, attrs map[string]string) {
		p.current().setDefault("media_"+name, anyValues(attrs))
		p.push(name, true)
	}
}

func endMediaRestriction(p *parser) {
	value, _ := p.pop("restriction")
	detail, ok := p.current().fields["media_restriction"].(map[string]any)
	if pytext.Strip(value) == "" || !ok {
		return
	}
	var countries []any
	for _, country := range strings.Split(value, " ") {
		countries = append(countries, pytext.Lower(pytext.Strip(country)))
	}
	detail["content"] = countries
}

func endMediaField(name string) endHandler {
	return func(p *parser) {
		value, _ := p.pop(name)
		if pytext.Strip(value) == "" {
			return
		}
		if detail, ok := p.current().fields["media_"+name].(map[string]any); ok {
			detail["content"] = value
		}
	}
}

func startMediaCredit(p *parser, attrs map[string]string) {
	appendTo(p.current(), "media_credit", anyValues(attrs))
	p.push("credit", true)
}

func (p *parser) lastDetail(list string) map[string]any {
	if found, _ := p.current().fields[list].([]any); len(found) > 0 {
		detail, _ := found[len(found)-1].(map[string]any)
		return detail
	}
	return map[string]any{}
}

func endMediaCredit(p *parser) {
	if value, _ := p.pop("credit"); pytext.Strip(value) != "" {
		p.lastDetail("media_credit")["content"] = value
	}
}

func startMediaContent(p *parser, attrs map[string]string) {
	appendTo(p.current(), "media_content", anyValues(attrs))
}

func startMediaThumbnail(p *parser, attrs map[string]string) {
	p.push("url", true)
	appendTo(p.current(), "media_thumbnail", anyValues(attrs))
}

func endMediaThumbnail(p *parser) {
	if value, _ := p.pop("url"); pytext.Strip(value) != "" {
		if detail := p.lastDetail("media_thumbnail"); detail["url"] == nil {
			detail["url"] = value
		}
	}
}

func startMediaPlayer(p *parser, attrs map[string]string) {
	p.push("media_player", false)
	p.current().set("media_player", anyValues(attrs))
}

func endMediaPlayer(p *parser) {
	value := optional(p.pop("media_player"))
	if detail, ok := p.current().fields["media_player"].(map[string]any); ok {
		detail["content"] = value
	}
}
