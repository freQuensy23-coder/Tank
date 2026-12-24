package opscard

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/sourceparse/pyurl"
)

const (
	space         = `[\s\x0b\x1c-\x1f\x{85}\p{Z}]`
	channelPrefix = "-100"
)

var (
	markup = []struct {
		expr        *regexp.Regexp
		replacement string
	}{
		{regexp.MustCompile(`</?[A-Za-z][^>]*>`), " "},
		{regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)`), ""},
		{regexp.MustCompile(`\[([^\]]+)\]\([^)]*\)`), "${1}"},
		{regexp.MustCompile(`(?m)^` + space + `{0,3}#{1,6}` + space + `*`), ""},
		{regexp.MustCompile("[*`_]{1,3}"), ""},
	}
	summaryHeading = regexp.MustCompile(`(?is)^.*?#{1,6}` + space + `*Summary` + space + `*`)
	sentenceEnd    = regexp.MustCompile(`[.!?]` + space + `+[A-ZА-Я]`)
	markets        = map[string]string{"SPOT": "спот", "PERP": "бессрочный контракт"}
	states         = map[string]string{
		"preopen":   "до открытия торгов",
		"live":      "торги открыты",
		"suspend":   "торги приостановлены",
		"suspended": "торги приостановлены",
		"trading":   "торги открыты",
	}
	parameters = []field{
		{"status", "статус"},
		{"base", "базовый актив"},
		{"quote", "валюта котировки"},
		{"market_type", "рынок"},
		{"contract_type", "тип контракта"},
		{"symbol", "инструмент"},
	}
)

func plain(text string, limit int) string {
	text = pytext.UnescapeHTML(text)
	for _, m := range markup {
		text = m.expr.ReplaceAllString(text, m.replacement)
	}
	return clipped(text, limit)
}

func clipped(text string, limit int) string {
	return pytext.ClipUTF16(pytext.CollapseSpace(text), limit)
}

func shown(value any) string {
	if !record.Truthy(value) {
		return ""
	}
	return record.PyStr(value)
}

func summary(f Facts) (title, text string) {
	title = plain(f.Title, 180)
	raw, given := f.Body, f.Body != ""
	if !given {
		raw = shown(f.Quoted)
		_, given = f.Quoted.(string)
	}
	if given {
		if data, err := record.Decode([]byte(raw)); err == nil {
			if change, ok := data.(record.Record); ok {
				return instrument(change, title)
			}
		}
	}
	if at := summaryHeading.FindStringIndex(raw); at != nil {
		raw = raw[at[1]:]
	}
	cleaned := plain(raw, 2000)
	if title != "" {
		if rest, repeated := strings.CutPrefix(cleaned, title); repeated {
			cleaned = strings.TrimLeft(rest, " —:-")
		}
	}
	if strings.HasPrefix(pytext.Lower(cleaned), "title:") {
		return title, ""
	}
	if at := sentenceEnd.FindStringIndex(cleaned); at != nil {
		_, next := utf8.DecodeLastRuneInString(cleaned[:at[1]])
		cleaned = pytext.RStrip(cleaned[:at[1]-next])
	}
	return title, clipped(cleaned, 320)
}

func instrument(change record.Record, title string) (string, string) {
	before, hadBefore := change["before"].(record.Record)
	after, hasAfter := change["after"].(record.Record)
	if !hadBefore && !hasAfter {
		return title, ""
	}
	current := after
	if len(current) == 0 {
		current = before
	}
	symbol, venue := shown(current["symbol"]), shown(current["venue"])
	if symbol == "" {
		symbol = title
	}
	if venue == "" {
		venue = "Биржа"
	}
	name := pytext.Upper(venue) + " · " + symbol
	if market := markets[pytext.Upper(record.PyStr(current["market_type"]))]; market != "" {
		name += " · " + market
	}
	title = plain(name, 180)
	switch {
	case change["before"] == nil:
		return title, "Инструмент добавлен в список биржи"
	case change["after"] == nil:
		return title, "Инструмент удалён из списка биржи"
	}
	var changes []string
	for _, p := range parameters {
		if was, is := before[p.label], after[p.label]; !record.Equal(was, is) && len(changes) < 3 {
			changes = append(changes, p.value+": "+state(was)+" → "+state(is))
		}
	}
	if len(changes) == 0 {
		return title, "Изменились параметры инструмента"
	}
	return title, strings.Join(changes, "; ")
}

func state(value any) string {
	if known, ok := states[record.PyStr(value)]; ok {
		return known
	}
	return plain(shown(value), 60)
}

func percent(share float64) string {
	return strconv.FormatFloat(share*100, 'f', 0, 64) + "%"
}

func telegramLink(m MessageRef) string {
	chat, isChannel := strings.CutPrefix(strconv.FormatInt(m.ChatID, 10), channelPrefix)
	if !isChannel || chat == "" {
		return ""
	}
	return "https://t.me/c/" + chat + "/" + strconv.FormatInt(m.MessageID, 10)
}

func safeLink(raw string) string {
	parts, err := pyurl.Split(raw)
	if err != nil || (parts.Scheme != "http" && parts.Scheme != "https") || parts.Hostname() == "" {
		return ""
	}
	if at := strings.LastIndexByte(parts.Netloc, '@'); at >= 0 {
		if user, password, _ := strings.Cut(parts.Netloc[:at], ":"); user != "" || password != "" {
			return ""
		}
	}
	return raw
}
