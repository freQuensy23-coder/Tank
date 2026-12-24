package opscard

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/store/newsdb"
)

const (
	codeQueued     = "QUEUED"
	codeRejected   = "JEV_REJECTED"
	codeAnalyzing  = "ANALYZING"
	codeReminded   = "AGENT_REMINDED"
	codeNoEvent    = "AGENT_REJECTED"
	codeIncomplete = "INCOMPLETE"
	codeBelowMajor = "BELOW_MAJOR"
	codeConfirmed  = "CORROBORATION"
	codeBlocked    = "PUBLICATION_BLOCKED"
	codeSent       = "ALERT_SENT"
	codeCardQueued = "ALERT_QUEUED"
	codeCardFailed = "ALERT_FAILED"
	codeFailed     = "PROCESSING_FAILED"
	codeExpired    = "PROCESSING_EXPIRED"

	analysisIncomplete = "ANALYSIS_INCOMPLETE"
	executionFailed    = "AGENT_EXECUTION_FAILED"
	noObservation      = "NATIVE_TURN_COMPLETED_WITHOUT_OBSERVATION"

	labelFilter = "Фильтр"
	labelAgent  = "Агент"
	labelAlerts = "Alerts"
	labelMarket = "Рынок"
)

var (
	reasons = map[string]string{
		"BELOW_MAJOR":                      "Значимость ниже порога публикации MAJOR",
		"LOW_CERTAINTY":                    "Недостаточно подтверждений события",
		"STALE":                            "Событие устарело",
		"INVALIDATED":                      "Событие опровергнуто",
		"NO_MATERIAL_CHANGE":               "Нет существенных изменений для новой карточки",
		"STALE_STATE_CHANGE":               "Изменение события уже устарело",
		"TERMINAL_EVENT":                   "Событие закрыто или объединено с другим",
		"FIRST_CARD_ALREADY_GENERATED":     "Карточка этого события уже подготовлена",
		analysisIncomplete:                 "Не завершён анализ токенов",
		executionFailed:                    "Ошибка выполнения агента",
		noObservation:                      "Агент не записал ни событие, ни решение об отклонении",
		"AGENT_REMINDED":                   "Агент не вернул результат, отправлено напоминание",
		newsdb.OutcomeAgentIncomplete:      "Агент так и не записал событие или решение об отклонении, напоминания исчерпаны; материал можно отправить на повторный анализ",
		newsdb.OutcomeSessionFailed:        "Сессия агента завершилась ошибкой; материал можно отправить на повторный анализ",
		newsdb.OutcomeAssessmentIncomplete: "Агент зарегистрировал событие, но так и не оценил его значимость, напоминания исчерпаны",
	}
	classes = map[string]string{
		"LOW":              "низкая",
		"MATERIAL":         "существенная",
		"MAJOR":            "высокая",
		"STRUCTURAL_SHOCK": "структурное изменение",
	}
	waitingFor = map[string]string{
		"анализ материала":               "Ожидает решения агента",
		"оценка значимости":              "Ожидает оценки значимости",
		"определение затронутых токенов": "Ожидает определения затронутых токенов",
		"рыночный анализ":                "Ожидает рыночного анализа",
		"решение по токенам":             "Ожидает решения по токенам",
		"решение о публикации":           "Ожидает решения о публикации",
	}
	timeoutText = strings.NewReplacer("TimeoutError", "превышено время ожидания")
	httpError   = regexp.MustCompile(`^HTTP (\d+)$`)
)

type field struct {
	label, value string
}

type result struct {
	code, status, reason, link string
	fields                     []field
}

type failure struct {
	code, reason, agent string
}

type ladder struct {
	f         Facts
	limits    Limits
	now       time.Time
	fields    []field
	completed bool
	finished  bool
	accepted  bool
	failure   *failure
	refusal   *Refusal
	sent      bool
	previous  bool
}

func decide(f Facts, limits Limits, now time.Time) result {
	l := newLadder(f, limits, now)
	for _, step := range []func() (result, bool){
		l.card, l.failed, l.filteredOut, l.reminded, l.rejected, l.refused, l.confirmed, l.belowMajor,
	} {
		if found, ok := step(); ok {
			return found
		}
	}
	return l.progress()
}

func newLadder(f Facts, limits Limits, now time.Time) *ladder {
	working := f.Session != nil && f.Session.Working
	done := f.Status == rows.ItemDone
	l := &ladder{f: f, limits: limits, now: now, completed: done && f.Reading != nil && !working}
	l.finished = l.completed || (done && f.Reading == nil)
	l.accepted = f.Session != nil && f.Session.Accepted && f.Status != rows.ItemNew && f.Status != rows.ItemExpired
	l.failure = l.findFailure()
	l.refusal = l.validRefusal()
	l.sent = f.Card != nil && f.Card.Status == rows.TelegramSent
	l.previous = f.Card != nil && (f.Card.At.Before(f.ObservedAt) ||
		l.assessedAt().After(f.Card.At) || (l.refusal != nil && l.refusal.At.After(f.Card.At)) || l.failure != nil)
	l.fields = []field{{labelFilter, l.filterText()}, {labelAgent, l.agentText()}}
	return l
}

func (l *ladder) class() string {
	if l.f.Event == nil {
		return ""
	}
	return l.f.Event.Class
}

func (l *ladder) assessedAt() time.Time {
	if l.class() == "" {
		return time.Time{}
	}
	return l.f.Event.AssessedAt
}

func (l *ladder) reminders(sent int) string {
	return fmt.Sprintf("%d/%d", sent, l.limits.Reminders)
}

func (l *ladder) filterText() string {
	switch {
	case l.f.Relevance == nil:
		return "ожидает проверки"
	case l.f.Bypassed:
		return "пропущен"
	}
	text := "пройден"
	if l.f.Status == rows.ItemFilteredOut {
		text = "отсеяно"
	}
	text += " · релевантность " + percent(*l.f.Relevance)
	if l.limits.Cutoff != nil {
		text += ", порог " + percent(*l.limits.Cutoff)
	}
	return text
}

func (l *ladder) agentText() string {
	class := l.class()
	switch {
	case class != "":
		name := classes[class]
		if name == "" {
			name = class
		}
		return "значимость — " + name + " (" + class + ")"
	case l.f.Event != nil && l.finished:
		return "событие выделено; оценка значимости отсутствует"
	case l.f.Event != nil:
		return "событие выделено; оценивает значимость"
	case l.finished:
		return "работа остановлена"
	case l.accepted:
		return "материал передан, решение ещё не получено"
	case l.f.Session != nil || (l.f.Relevance != nil && l.f.Status != rows.ItemFilteredOut):
		return "ожидает в очереди"
	}
	return "ещё не получил материал"
}

func (l *ladder) findFailure() *failure {
	f := l.f
	reminders, class := 0, "тип не записан"
	if f.Session != nil {
		reminders = f.Session.Reminders
		if f.Session.Reason != "" {
			class = f.Session.Reason
		}
	}
	code := codeFailed
	switch f.Status {
	case rows.ItemDone:
		switch {
		case f.Outcome == newsdb.OutcomeSessionFailed:
			return &failure{code: code, reason: executionFailed}
		case f.Outcome == newsdb.OutcomeAssessmentIncomplete && f.Reading != nil && l.class() == "":
			return &failure{
				code: code, reason: f.Outcome,
				agent: "событие выделено, но не оценено, напоминания исчерпаны (" + l.reminders(reminders) + ")",
			}
		}
		return nil
	case rows.ItemExpired:
		code = codeExpired
	case rows.ItemFailed:
	default:
		return nil
	}
	switch f.Outcome {
	case newsdb.OutcomeAgentIncomplete:
		return &failure{
			code: code, reason: f.Outcome,
			agent: "не вернул результат, напоминания исчерпаны (" + l.reminders(reminders) + ")",
		}
	case newsdb.OutcomeSessionFailed:
		return &failure{code: code, reason: executionFailed, agent: "сессия завершилась ошибкой (" + class + ")"}
	}
	class = f.Outcome
	if class == "" {
		class = string(f.Status)
	}
	return &failure{code: code, reason: "Этап " + l.stage() + "; " + class}
}

func (l *ladder) stage() string {
	switch {
	case l.f.Session != nil:
		return "AGENT_MESSAGE"
	case !l.f.Fetched:
		return "загрузка страницы"
	case l.f.Relevance == nil:
		return "FILTER_ITEM"
	}
	return "ROUTE_ITEM"
}

func (l *ladder) validRefusal() *Refusal {
	refused := l.f.Refusal
	if refused == nil || l.f.Reading == nil || refused.At.Before(l.f.Reading.At) || refused.At.Before(l.assessedAt()) {
		return nil
	}
	if event := l.f.Event; refused.Reason == analysisIncomplete && event != nil &&
		(refused.At.Before(event.MappedAt) || refused.At.Before(event.AnalysedAt)) {
		return nil
	}
	return refused
}

func (l *ladder) end(code, status, alerts, reason string) (result, bool) {
	return result{code: code, status: status, reason: reason, fields: append(l.fields, field{labelAlerts, alerts})}, true
}

func (l *ladder) agent(text string) {
	l.fields[1].value = text
}

func (l *ladder) card() (result, bool) {
	card := l.f.Card
	if card == nil || l.previous {
		return result{}, false
	}
	if l.sent {
		found, _ := l.end(codeSent, "Опубликовано в Alerts", "доставлено", "")
		found.link = telegramLink(card.Sent)
		return found, true
	}
	if card.Status == rows.TelegramFailed {
		reason := "Доставка не выполнена; попыток: " + strconv.Itoa(card.Attempts)
		if http := httpError.FindStringSubmatch(card.Error); http != nil {
			reason += "; Telegram HTTP " + http[1]
		} else if card.Error != "" {
			reason += "; " + plain(card.Error, 100)
		}
		return l.end(codeCardFailed, "Ошибка доставки в Alerts", "доставка завершилась ошибкой", reason)
	}
	reason := ""
	switch {
	case card.Attempts == 0 && card.Due.After(l.now):
		reason = "Отправка запланирована на " + card.Due.UTC().Format("15:04 UTC")
	case card.Error != "":
		reason = "Ожидает повторной отправки после ошибки Telegram"
	}
	return l.end(codeCardQueued, "Ожидает отправки в Alerts", "карточка подготовлена, ожидает отправки", reason)
}

func (l *ladder) failed() (result, bool) {
	if l.failure == nil {
		return result{}, false
	}
	if l.failure.agent != "" {
		l.agent(l.failure.agent)
	}
	status := "Ошибка обработки"
	if l.failure.code == codeExpired {
		status = "Истёк срок обработки"
	}
	return l.end(l.failure.code, status, "не отправлено", timeoutText.Replace(reasonText(l.failure.reason)))
}

func (l *ladder) filteredOut() (result, bool) {
	if l.f.Status != rows.ItemFilteredOut {
		return result{}, false
	}
	return l.end(codeRejected, "Отсеяно фильтром", "не отправлено — материал отсеян до анализа", "Релевантность ниже порога")
}

func (l *ladder) reminded() (result, bool) {
	session := l.f.Session
	if session == nil {
		return result{}, false
	}
	if l.f.Status == rows.ItemWithAgent && session.ResultReminder > 0 {
		l.agent("результат не возвращён, отправлено напоминание")
		return l.end(codeReminded, "Агент не вернул результат, напоминание "+l.reminders(session.ResultReminder),
			"ожидает результата агента", "Агенту напомнено вернуть результат в требуемом формате")
	}
	if l.f.Status == rows.ItemDone && l.f.Reading != nil && l.f.Event != nil && l.class() == "" &&
		session.AssessmentReminder > 0 && (session.Working || session.Reminders < l.limits.Reminders) {
		l.agent("событие выделено; оценка не получена, отправлено напоминание")
		return l.end(codeReminded, "Агент не оценил событие, напоминание "+l.reminders(session.AssessmentReminder),
			"ожидает оценки значимости", "Агенту напомнено оценить событие или объединить его с более ранним")
	}
	return result{}, false
}

func (l *ladder) rejected() (result, bool) {
	if l.f.Status != rows.ItemDone || l.f.Reading != nil {
		return result{}, false
	}
	reason, explicit := strings.CutPrefix(l.f.Outcome, newsdb.OutcomeNoEventPrefix)
	if reason == noObservation || (reason == "" && !explicit) {
		text := "Отсутствует запись события или явного отклонения"
		if reason != "" {
			text = reasonText(reason)
		}
		l.agent("решение по материалу отсутствует")
		return l.end(codeIncomplete, "Агент не оставил решения", "не отправлено", text)
	}
	text := "Причина отказа не записана"
	if reason != "" && explicit {
		text = reasonText(reason)
	}
	l.agent("не признал материал событием")
	return l.end(codeNoEvent, "Отклонено агентом", "не отправлено", text)
}

func (l *ladder) refused() (result, bool) {
	if l.refusal == nil {
		return result{}, false
	}
	reason := reasonText(l.refusal.Reason)
	if event := l.f.Event; l.refusal.Reason == analysisIncomplete && event != nil {
		var missing []string
		if tokens := without(event.AnalysisSet, event.TruthTokens); len(tokens) > 0 {
			missing = append(missing, "рыночные данные: "+symbols(tokens))
		}
		if tokens := without(event.AnalysisSet, event.DecidedTokens); len(tokens) > 0 {
			missing = append(missing, "решения: "+symbols(tokens))
		}
		if !event.Mapped {
			missing = append(missing, "не определены затронутые токены")
		}
		if len(missing) > 0 {
			reason += ": " + strings.Join(missing, "; ")
		}
	}
	if l.sent {
		return l.end(codeBlocked, "Обновление не опубликовано в Alerts", "обновление отклонено", reason)
	}
	return l.end(codeBlocked, "Не опубликовано в Alerts", "публикация отклонена", reason)
}

func (l *ladder) confirmed() (result, bool) {
	if !l.sent || !l.finished || !l.f.Reading.Corroborates || l.assessedAt().After(l.f.Card.At) {
		return result{}, false
	}
	l.agent("добавил подтверждение к существующему событию")
	return l.end(codeConfirmed, "Подтверждение существующего события", "новая карточка не создавалась", "")
}

func (l *ladder) belowMajor() (result, bool) {
	switch l.class() {
	case "", "MAJOR", "STRUCTURAL_SHOCK":
		return result{}, false
	}
	var codes, texts []string
	for _, code := range l.f.Event.ClassReasons {
		if !slices.Contains(codes, code) && len(codes) < 2 {
			codes, texts = append(codes, code), append(texts, reasonText(code))
		}
	}
	return l.end(codeBelowMajor, "Ниже порога Alerts", "не отправлено — ниже порога MAJOR", strings.Join(texts, "; "))
}

func (l *ladder) progress() result {
	missing, reached := l.nextStep()
	const alerts = "публикация не запрошена"
	switch {
	case l.finished:
		found, _ := l.end(codeIncomplete, "Анализ не завершён", alerts, "Не выполнено: "+missing)
		return found
	case l.accepted || l.f.Event != nil:
		found, _ := l.end(codeAnalyzing, waitingFor[reached], alerts, "")
		return found
	}
	status := "В очереди к агенту"
	if l.f.Relevance == nil {
		status = "В очереди на фильтр"
	}
	found, _ := l.end(codeQueued, status, alerts, "")
	return found
}

func (l *ladder) nextStep() (missing, reached string) {
	event := l.f.Event
	switch {
	case event == nil:
		return "решение, является ли материал событием", "анализ материала"
	case event.Class == "":
		return "оценка значимости события", "оценка значимости"
	case !event.Mapped:
		return "определение затронутых токенов", "определение затронутых токенов"
	}
	tokens := unique(event.AnalysisSet)
	truths, decisions := without(tokens, event.TruthTokens), without(tokens, event.DecidedTokens)
	l.fields = append(l.fields, field{labelMarket, fmt.Sprintf("данные: %d/%d токенов; решения: %d/%d",
		len(tokens)-len(truths), len(tokens), len(tokens)-len(decisions), len(tokens))})
	switch {
	case len(truths) > 0:
		return "рыночный анализ: " + symbols(truths), "рыночный анализ"
	case len(decisions) > 0:
		return "решение по токенам: " + symbols(decisions), "решение по токенам"
	}
	return "решение о публикации", "решение о публикации"
}

func reasonText(reason string) string {
	if known, ok := reasons[reason]; ok {
		return known
	}
	return plain(reason, 350)
}

func unique(tokens []string) []string {
	tokens = slices.Clone(tokens)
	slices.Sort(tokens)
	return slices.Compact(tokens)
}

func without(tokens, known []string) []string {
	return slices.DeleteFunc(unique(tokens), func(token string) bool { return slices.Contains(known, token) })
}

func symbols(tokens []string) string {
	names := make([]string, len(tokens))
	for i, token := range tokens {
		names[i] = token[strings.LastIndexByte(token, ':')+1:]
	}
	return strings.Join(names, ", ")
}
