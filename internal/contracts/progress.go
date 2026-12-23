package contracts

type Stage string

const (
	StageAnalysisUpdated    Stage = "ANALYSIS_UPDATED"
	StageReceived           Stage = "RECEIVED"
	StageEvidenceFetched    Stage = "EVIDENCE_FETCHED"
	StageJevPassed          Stage = "JEV_PASSED"
	StageJevRejected        Stage = "JEV_REJECTED"
	StageJevBypassed        Stage = "JEV_BYPASSED"
	StageAgentQueued        Stage = "AGENT_QUEUED"
	StageAgentAccepted      Stage = "AGENT_ACCEPTED"
	StageEventRecorded      Stage = "EVENT_RECORDED"
	StageObservationAdded   Stage = "OBSERVATION_ADDED"
	StageAgentRejected      Stage = "AGENT_REJECTED"
	StageAgentReminded      Stage = "AGENT_REMINDED"
	StageAssessed           Stage = "ASSESSED"
	StagePublicationBlocked Stage = "PUBLICATION_BLOCKED"
	StageAlertQueued        Stage = "ALERT_QUEUED"
	StageAlertSent          Stage = "ALERT_SENT"
	StageAlertFailed        Stage = "ALERT_FAILED"
	StageAgentCompleted     Stage = "AGENT_COMPLETED"
	StageProcessingFailed   Stage = "PROCESSING_FAILED"
	StageProcessingExpired  Stage = "PROCESSING_EXPIRED"
)

func StageTitle(s Stage) string {
	switch s {
	case StageAnalysisUpdated:
		return "Обновлён результат анализа"
	case StageReceived:
		return "Получен материал"
	case StageEvidenceFetched:
		return "Агент получил дополнительный источник"
	case StageJevPassed:
		return "Фильтр пройден"
	case StageJevRejected:
		return "Остановлен фильтром"
	case StageJevBypassed:
		return "Фильтр не требуется"
	case StageAgentQueued:
		return "Ожидает передачи агенту"
	case StageAgentAccepted:
		return "Передан агенту"
	case StageEventRecorded:
		return "Агент зарегистрировал событие"
	case StageObservationAdded:
		return "Агент добавил материал к событию"
	case StageAgentRejected:
		return "Агент не выделил событие"
	case StageAgentReminded:
		return "Агент не вернул результат, отправлено напоминание"
	case StageAssessed:
		return "Агент оценил значимость"
	case StagePublicationBlocked:
		return "Карточка не допущена к публикации"
	case StageAlertQueued:
		return "Карточка подготовлена, ожидает отправки в Alerts"
	case StageAlertSent:
		return "Карточка доставлена в Alerts"
	case StageAlertFailed:
		return "Карточка не доставлена в Alerts"
	case StageAgentCompleted:
		return "Агент завершил обработку материала"
	case StageProcessingFailed:
		return "Ошибка обработки"
	case StageProcessingExpired:
		return "Истёк срок обработки"
	}
	return ""
}
