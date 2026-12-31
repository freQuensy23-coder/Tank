package opscard

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

const (
	labelFilter = "Фильтр"
	labelAgent  = "Агент"
	labelStory  = "Та же история"
	labelAlerts = "Alerts"

	notAsked = "публикация не запрошена"
	notSent  = "не отправлено"
)

var (
	timeoutText = strings.NewReplacer("TimeoutError", "превышено время ожидания")
	httpError   = regexp.MustCompile(`^HTTP (\d+)$`)
)

type field struct {
	label, value string
}

type result struct {
	status, agent, alerts, reason, link string
}

func outcome(f Facts) result {
	switch {
	case f.Decision != nil:
		return decided(*f.Decision)
	case f.Status == rows.ItemFilteredOut:
		return result{
			status: "Отсеяно фильтром", agent: agentText(f), alerts: "не отправлено — материал отсеян до анализа",
			reason: "Релевантность ниже порога",
		}
	case f.Status == rows.ItemFailed || f.Status == rows.ItemExpired:
		return failed(f)
	}
	found := result{status: "В очереди на фильтр", agent: agentText(f), alerts: notAsked}
	switch {
	case taken(f):
		found.status = "Ожидает решения агента"
	case f.Relevance != nil:
		found.status = "В очереди к агенту"
	}
	return found
}

func decided(d Decision) result {
	found := result{status: "Решение: не отправлено", agent: "решение принято", alerts: notSent, reason: d.Reason}
	if !d.Send {
		return found
	}
	found.status, found.alerts = "Решение: отправлено в Alerts", "ожидает отправки"
	switch {
	case d.Delivery.Status == rows.TelegramSent:
		found.alerts, found.link = "доставлено", telegramLink(d.Delivery.Sent)
	case d.Delivery.Status == rows.TelegramFailed:
		found.alerts = "ошибка доставки; попыток: " + strconv.Itoa(d.Delivery.Attempts) + deliveryError(d.Delivery.Error)
	case d.Delivery.Error != "":
		found.alerts = "ожидает повторной отправки; попыток: " + strconv.Itoa(d.Delivery.Attempts) + deliveryError(d.Delivery.Error)
	}
	return found
}

func deliveryError(text string) string {
	if http := httpError.FindStringSubmatch(text); http != nil {
		return "; Telegram HTTP " + http[1]
	}
	return "; " + timeoutText.Replace(plain(text, 100))
}

func failed(f Facts) result {
	const again = "; материал можно отправить на повторный анализ"
	found := result{status: "Ошибка обработки", agent: agentText(f), alerts: notSent}
	switch f.Outcome {
	case newsdb.OutcomeAgentIncomplete:
		found.status, found.agent = "Не обработано: агент не принял решение", "решение не принято"
		found.reason = "Агент закончил работу без решения" + again
		return found
	case newsdb.OutcomeSessionFailed:
		class := "тип не записан"
		if f.Session != nil && f.Session.Reason != "" {
			class = f.Session.Reason
		}
		found.status, found.agent = "Не обработано: ошибка сессии", "сессия завершилась ошибкой ("+class+")"
		found.reason = "Сессия агента завершилась ошибкой" + again
		return found
	}
	if f.Status == rows.ItemExpired {
		found.status = "Истёк срок обработки"
	}
	class := f.Outcome
	if class == "" {
		class = string(f.Status)
	}
	found.reason = timeoutText.Replace(plain("Этап "+stage(f)+"; "+class, 350))
	return found
}

func stage(f Facts) string {
	switch {
	case !f.Fetched:
		return "загрузка страницы"
	case f.Relevance == nil:
		return "FILTER_ITEM"
	}
	return "ROUTE_ITEM"
}

func taken(f Facts) bool { return f.Session != nil && f.Session.Accepted }

func agentText(f Facts) string {
	switch {
	case taken(f):
		return "материал передан, решение ещё не получено"
	case f.Relevance != nil && f.Status != rows.ItemFilteredOut:
		return "ожидает в очереди"
	}
	return "ещё не получил материал"
}

func filterText(f Facts, cutoff *float64) string {
	switch {
	case f.Relevance == nil:
		return "ожидает проверки"
	case f.Bypassed:
		return "пропущен"
	}
	text := "пройден"
	if f.Status == rows.ItemFilteredOut {
		text = "отсеяно"
	}
	text += " · релевантность " + percent(*f.Relevance)
	if cutoff != nil {
		text += ", порог " + percent(*cutoff)
	}
	return text
}
