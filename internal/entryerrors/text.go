package entryerrors

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const (
	MessageLimit = 3900
	CaptionLimit = 1000
	Filename     = "entry-errors.txt"

	unlimited = -1
	space     = `[\s\x0b\x1c-\x1f\x{85}\p{Z}]`
)

var reasons = map[string]string{
	"ENTRY_WITHOUT_ID_OR_URL":      "Запись без идентификатора и ссылки",
	"INVALID_PUBLISHER_ENTRY":      "Запись не соответствует формату источника",
	"MALFORMED_FEED_DOCUMENT":      "Документ ленты повреждён, записи разобраны частично",
	"PENDING_PROPOSAL_UNAVAILABLE": "Отслеживаемое предложение не вернулось в ответе источника",
	"MISSING_FROM_RUN":             "Аккаунт X отсутствует в результате сбора",
	"NO_CURSOR":                    "Для аккаунта X не получен курсор",
	RunFailure:                     "Запуск сбора X в Apify завершился HTTP-ошибкой",
}

var relations = map[string]string{
	"quoted":     "процитированный пост",
	"replied_to": "пост, на который дан ответ",
	"linked":     "пост по ссылке",
}

var markup = []struct {
	expr        *regexp.Regexp
	replacement string
}{
	{regexp.MustCompile(`</?[A-Za-z][^>]*>`), " "},
	{regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)`), ""},
	{regexp.MustCompile(`\[([^\]]+)\]\([^)]*\)`), "${1}"},
	{regexp.MustCompile(`(?m)^` + space + `{0,3}#{1,6}` + space + `*`), ""},
	{regexp.MustCompile("[*`_]{1,3}"), ""},
}

type Notice struct {
	SourceID, SourceName, FeedURL string
	SeenAt                        time.Time
	Errors                        []contracts.EntryError
}

type Document struct {
	Filename, Text string
}

type Message struct {
	Text     string
	Document *Document
}

func (n Notice) Message() Message {
	text := n.render(true, unlimited)
	if escapedUnits(text) <= MessageLimit {
		return Message{Text: text}
	}
	return Message{Text: n.render(false, CaptionLimit), Document: &Document{Filename, text}}
}

func escapedUnits(text string) int {
	return pytext.UTF16Len(pytext.EscapeHTML(text))
}

func (n Notice) render(full bool, limit int) string {
	source := n.SourceID
	if n.SourceName != "" {
		source += " · " + n.SourceName
	}
	payload := n.sharedPayload()
	head := []string{
		"TANK OPS · Записи источника не разобраны",
		"Источник: " + plain(source, 200),
		"Лента: " + n.FeedURL,
		"Обнаружено: " + n.SeenAt.UTC().Format("2006-01-02 15:04:05 UTC"),
		"Новых записей с ошибкой: " + strconv.Itoa(len(n.Errors)),
	}
	if payload != "" {
		head = append(head, "sha256 ответа: "+payload)
	}
	if !full && n.carriesResponses() {
		head = append(head, "Запросы и ответы HTTP целиком, с заголовками и телами: в приложенном файле")
	}
	text := strings.Join(head, "\n")
	for i, e := range n.Errors {
		candidate := text + "\n\n" + entryBlock(i+1, e, payload != "", full)
		if limit != unlimited && escapedUnits(candidate+remaining(len(n.Errors)-i-1)) > limit {
			return text + remaining(len(n.Errors)-i)
		}
		text = candidate
	}
	return text
}

func remaining(count int) string {
	if count == 0 {
		return ""
	}
	return "\n\n… и ещё " + strconv.Itoa(count) + "; в приложенном файле"
}

func (n Notice) sharedPayload() string {
	if len(n.Errors) == 0 {
		return ""
	}
	digest := n.Errors[0].Digest
	for _, e := range n.Errors {
		if e.Digest != digest {
			return ""
		}
	}
	return digest
}

func (n Notice) carriesResponses() bool {
	for _, e := range n.Errors {
		if record.Truthy(e.Extra["response"]) || record.Truthy(e.Extra["diagnostics"]) {
			return true
		}
	}
	return false
}

func plain(text string, limit int) string {
	text = pytext.UnescapeHTML(text)
	for _, rule := range markup {
		text = rule.expr.ReplaceAllString(text, rule.replacement)
	}
	return pytext.ClipUTF16(pytext.CollapseSpace(text), limit)
}

func entryBlock(number int, e contracts.EntryError, payloadShown, full bool) string {
	reason := e.Reason
	if reason == "" {
		reason = "UNKNOWN"
	}
	title := strconv.Itoa(number) + ". "
	if label, ok := reasons[reason]; ok {
		title += label + " (" + reason + ")"
	} else {
		title += plain(reason, 200)
	}
	lines := []string{title}
	if parts := entryParts(e); len(parts) > 0 {
		lines = append(lines, "Запись: "+strings.Join(parts, " · "))
	}
	if excerpt := shown(e.Entry["excerpt"]); excerpt != "" {
		lines = append(lines, "Фрагмент: "+plain(excerpt, 200))
	}
	if e.Error != "" {
		lines = append(lines, "Ошибка: "+plain(e.Error, 300))
	}
	if response := e.Extra["response"]; record.Truthy(response) {
		lines = append(lines, runResponseLines(response, full)...)
	}
	if diagnostics := e.Extra["diagnostics"]; record.Truthy(diagnostics) {
		lines = append(lines, diagnosticsLines(diagnostics, full)...)
	}
	if e.EntrySHA256 != "" {
		lines = append(lines, "sha256 записи: "+e.EntrySHA256)
	}
	if e.Digest != "" && !payloadShown {
		lines = append(lines, "sha256 ответа: "+e.Digest)
	}
	return strings.Join(lines, "\n")
}

func entryParts(e contracts.EntryError) []string {
	var parts []string
	if e.EntryIndex != nil {
		parts = append(parts, "№"+strconv.Itoa(*e.EntryIndex)+" в ответе")
	}
	if title := shown(e.Entry["title"]); title != "" {
		parts = append(parts, "«"+plain(title, 160)+"»")
	}
	for _, name := range []string{"id", "link"} {
		if value := shown(e.Entry[name]); value != "" {
			parts = append(parts, plain(value, 200))
		}
	}
	if e.ProposalID != "" {
		parts = append(parts, "предложение "+plain(e.ProposalID, 120))
	}
	account, ofAccount := e.Extra["account"]
	switch {
	case record.Truthy(account):
		parts = append(parts, "аккаунт @"+plain(record.PyStr(account), 60))
		if reference := e.Extra["referenced_post"]; record.Truthy(reference) {
			relation, ok := relations[shown(member(reference, "relation"))]
			if !ok {
				relation = "пост"
			}
			parts = append(parts, relation+" "+printed(reference, "url")+" в посте "+printed(reference, "in"))
		}
	case ofAccount:
		parts = append(parts, "весь запуск сбора X")
	}
	return parts
}
