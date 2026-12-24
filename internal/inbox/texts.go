package inbox

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/pytext"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/richmsg"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/tgformat"
)

const (
	noSessionText      = "Не нашёл сессию агента для этого сообщения. Ответьте на карточку Tank."
	notHandledText     = "Не удалось обработать сообщение, агент его не получил. Отправьте его ещё раз ответом на то же сообщение Tank."
	failedText         = "Агент не ответил: ход сессии завершился ошибкой. Сессия сохранена, вопрос можно задать ещё раз."
	opsUnmatchedText   = "Не нашёл материал для этого сообщения. Ответьте на сообщение Tank Ops о конкретном материале."
	opsFilteredText    = "Продолжить нельзя: агент не получал этот материал, его отсеял фильтр. Сессии по нему нет."
	opsWaitingText     = "Продолжить пока нельзя: материал ещё не передан агенту, сессии по нему нет."
	opsNotReceivedText = "Продолжить нельзя: агент не получал этот материал (%s). Сессии по нему нет."
	opsLostText        = "Продолжить нельзя: не нашёл сессию агента, которая разбирала этот материал."
	tooLargeText       = "Файл больше 20 МБ, Telegram не даёт боту его скачать. Пришлите файл поменьше."

	stageFailed  = "ошибка обработки"
	stageExpired = "истёк срок обработки"

	noText          = "(без текста)"
	unavailableFile = "файл недоступен"
	closingLine     = "Твоё последнее сообщение в этом ходе уйдёт пользователю ответом в Telegram; " +
		"файл можно отправить тулом send_telegram_file."

	referenceLimit = 1024
)

const (
	reasonTooLarge    = "FILE_TOO_LARGE"
	reasonUnmatched   = "UNMATCHED"
	reasonArchived    = "ARCHIVED"
	reasonNoSession   = "NO_SESSION"
	reasonFiltered    = "JEV_REJECTED"
	reasonNotReceived = "NOT_YET_RECEIVED"
	reasonFailed      = "PROCESSING_FAILED"
	reasonExpired     = "PROCESSING_EXPIRED"
	reasonLost        = "SESSION_NOT_FOUND"
)

var tag = regexp.MustCompile(`<[^>]+>`)

type attached struct {
	filename, path string
	size           int64
}

func questionText(reference, itemID, text string, files []attached) string {
	lines := []string{"Пришёл фоллоуап через Telegram на сообщение с текстом:\n" + pytext.Slice(reference, 0, referenceLimit)}
	if itemID != "" {
		lines = append(lines, fmt.Sprintf("Вопрос задан в чате Tank Ops о материале %s; ответ уйдёт туда же.", itemID))
	}
	if text == "" {
		text = noText
	}
	lines = append(lines, text)
	for _, file := range files {
		place := file.path
		if place == "" {
			place = unavailableFile
		}
		lines = append(lines, fmt.Sprintf("Пользователь приложил файл %s (%d байт): %s.", file.filename, file.size, place))
	}
	return strings.Join(append(lines, closingLine), "\n\n")
}

func cardText(body rows.CardBody) (string, error) {
	if len(body.RichMessage) > 0 {
		rich, err := record.Decode(body.RichMessage)
		if err != nil {
			return "", err
		}
		if record.Truthy(rich) {
			return pytext.CollapseSpace(richmsg.Flatten(rich)), nil
		}
	}
	return pytext.CollapseSpace(pytext.UnescapeHTML(tag.ReplaceAllString(tgformat.CardHTML(body.Text), ""))), nil
}

func withoutSession(status rows.ItemStatus) (text, reason string) {
	switch status {
	case rows.ItemFilteredOut:
		return opsFilteredText, reasonFiltered
	case rows.ItemNew:
		return opsWaitingText, reasonNotReceived
	case rows.ItemFailed:
		return fmt.Sprintf(opsNotReceivedText, stageFailed), reasonFailed
	case rows.ItemExpired:
		return fmt.Sprintf(opsNotReceivedText, stageExpired), reasonExpired
	}
	return opsLostText, reasonLost
}
