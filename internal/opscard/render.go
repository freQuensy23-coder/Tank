package opscard

import (
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

const (
	instrumentSource = "S14"

	currentCardLabel  = "Карточка в Alerts"
	previousCardLabel = "Предыдущая карточка в Alerts"
)

type Limits struct {
	Reminders int
	Cutoff    *float64
}

type View struct {
	Code, Status, HTML string
}

func Render(f Facts, limits Limits, now time.Time) View {
	result := decide(f, limits, now)
	title, text := summary(f)
	if f.SourceID != instrumentSource && f.Event != nil && f.Event.Statement != "" {
		title, text = plain(f.Event.Statement, 450), ""
	}
	if text == title {
		text = ""
	}
	lines := []string{bold(result.status)}
	if title != "" {
		lines = append(lines, bold(title))
	}
	if text != "" {
		lines = append(lines, pytext.EscapeHTML(text))
	}
	lines = append(lines, "")
	for _, line := range result.fields {
		lines = append(lines, "<b>"+line.label+":</b> "+pytext.EscapeHTML(plain(line.value, 400)))
	}
	if result.reason != "" {
		lines = append(lines, "<b>Причина:</b> "+pytext.EscapeHTML(plain(result.reason, 450)))
	}
	name := f.SourceName
	if name == "" {
		name = f.SourceID
	}
	source := pytext.EscapeHTML(plain(name, 100))
	if url := safeLink(f.URL); url != "" {
		source = anchor(url, source+" · источник")
	}
	lines = append(lines, "", source)
	link, label := result.link, currentCardLabel
	if link == "" && f.LastSent != nil {
		link, label = telegramLink(*f.LastSent), previousCardLabel
	}
	if link != "" {
		lines = append(lines, anchor(link, label))
	}
	return View{Code: result.code, Status: result.status, HTML: pytext.Strip(strings.Join(lines, "\n"))}
}

func bold(text string) string {
	return "<b>" + pytext.EscapeHTML(text) + "</b>"
}

func anchor(url, label string) string {
	return `<a href="` + pytext.EscapeHTML(url) + `">` + label + "</a>"
}
