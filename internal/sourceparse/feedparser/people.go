package feedparser

import (
	"github.com/freQuensy23-coder/Tank/internal/fault"
)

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
