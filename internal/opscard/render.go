package opscard

import (
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

func render(f Facts, cutoff *float64) string {
	found := outcome(f)
	title, text := summary(f)
	lines := []string{bold(found.status)}
	if title != "" {
		lines = append(lines, bold(title))
	}
	if text != "" && text != title {
		lines = append(lines, pytext.EscapeHTML(text))
	}
	lines = append(lines, "")
	for _, line := range []field{
		{labelFilter, filterText(f, cutoff)}, {labelAgent, found.agent}, {labelStory, f.HandedTo}, {labelAlerts, found.alerts},
	} {
		if line.value != "" {
			lines = append(lines, "<b>"+line.label+":</b> "+pytext.EscapeHTML(clipped(line.value, 450)))
		}
	}
	if found.reason != "" {
		lines = append(lines, "<b>Причина:</b> "+pytext.EscapeHTML(found.reason))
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
	if found.link != "" {
		lines = append(lines, anchor(found.link, "Сообщение в Alerts"))
	}
	return pytext.Strip(strings.Join(lines, "\n"))
}

func bold(text string) string {
	return "<b>" + pytext.EscapeHTML(text) + "</b>"
}

func anchor(url, label string) string {
	return `<a href="` + pytext.EscapeHTML(url) + `">` + label + "</a>"
}
