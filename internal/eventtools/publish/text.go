package publish

import (
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

const (
	mostTokens       = 3
	unconfirmedEvent = "the event itself; no reliable source has confirmed it"
	noOfficialSource = "no official source for this yet"
	onlyLikely       = "likely, but not proven"
	unresolved       = "UNRESOLVED:"
	separator        = " · "
)

func sourceType(class string) string {
	switch class {
	case "PRIMARY":
		return "official source"
	case "TECHNICAL_EVIDENCE":
		return "code repository"
	case "SOCIAL_LEAD":
		return "X post"
	}
	return "media report"
}

func (l labels) token(id string) string {
	if known := l.tokens[id]; known != "" {
		return known
	}
	return strings.TrimPrefix(id, unresolved)
}

func (l labels) tokenList(ids []string) string {
	names := make([]string, 0, mostTokens)
	for _, id := range ids[:min(len(ids), mostTokens)] {
		names = append(names, l.token(id))
	}
	text := strings.Join(names, ", ")
	if more := len(ids) - mostTokens; more > 0 {
		text += " +" + strconv.Itoa(more)
	}
	return text
}

func (l labels) source(s contracts.CardSource) string {
	if s.Author != "" {
		return "@" + s.Author + " on " + l.sources[s.SourceID]
	}
	if name := l.sources[s.SourceID]; name != "" {
		return name
	}
	if host := hostOf(s.URL); host != "" {
		return host
	}
	return "source"
}

func hostOf(address string) string {
	_, rest, found := strings.Cut(address, "://")
	if !found {
		return ""
	}
	host := rest
	if end := strings.IndexAny(rest, "/?#"); end >= 0 {
		host = rest[:end]
	}
	return strings.TrimPrefix(strings.ToLower(host), "www.")
}

func shownTime(at time.Time, precision rows.Precision) string {
	at = at.UTC()
	switch precision {
	case rows.PrecisionDay:
		return at.Format("2 Jan 2006")
	case rows.PrecisionHour:
		return at.Format("2 Jan 15:00") + " UTC"
	}
	return at.Format("2 Jan 15:04") + " UTC"
}

func age(passed time.Duration) string {
	days := max(1, int(passed/(24*time.Hour)))
	if days == 1 {
		return "1 day old"
	}
	return strconv.Itoa(days) + " days old"
}

type shortCard struct {
	kind    rows.CardKind
	event   rows.Event
	news    contracts.CardNews
	carried []string
	minutes int
	now     time.Time
}

func (c shortCard) missing() string {
	switch {
	case c.news.NotConfirmed != "" || c.news.Link == rows.LinkDenial:
		return c.news.NotConfirmed
	case c.event.Certainty == "LOW":
		return unconfirmedEvent
	case !c.news.Verified:
		return noOfficialSource
	case c.event.Certainty == "MEDIUM":
		return onlyLikely
	}
	return ""
}

func (l labels) compose(c shortCard) (text string, link *rows.CardLink) {
	header := []string{}
	if c.kind == rows.CardUpdate {
		header = append(header, "UPDATE")
	}
	if c.news.Link == rows.LinkDenial {
		header = append(header, "DENIED")
	}
	level := c.event.Class.Name()
	unconfirmed := c.event.Certainty == "LOW" && c.news.Link != rows.LinkDenial
	if unconfirmed {
		level += ", unconfirmed"
	}
	header = append(header, level)
	if tokens := l.tokenList(c.event.TokenIDs); tokens != "" {
		header = append(header, tokens)
	}
	header = append(header, sourceType(c.news.Source.Class))
	if c.news.OldSince != nil {
		header = append(header, age(c.now.Sub(*c.news.OldSince)))
	}
	lines := append([]string{strings.Join(header, separator)}, c.carried...)
	lines = append(lines, c.news.What, "Why it matters: "+c.news.Why)
	if missing := c.missing(); missing != "" {
		lines = append(lines, "Not confirmed: "+missing)
	}
	name := l.source(c.news.Source)
	last := []string{name, shownTime(c.news.At, c.news.Precision)}
	if c.kind == rows.CardFirst {
		last = append(last, "deep report in about "+strconv.Itoa(c.minutes)+" minutes")
	}
	link = &rows.CardLink{Text: name}
	if address := c.news.Source.URL; strings.HasPrefix(address, "https://") || strings.HasPrefix(address, "http://") {
		link.URL = address
	}
	return strings.Join(append(lines, strings.Join(last, separator)), "\n"), link
}
