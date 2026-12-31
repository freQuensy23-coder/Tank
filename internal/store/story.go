package store

func StoryOf(eventID string) string {
	return `WITH RECURSIVE story AS (
	SELECT ` + eventID + ` AS event_id
	UNION
	SELECT e.event_id FROM tank.events e JOIN story s ON e.merged_into = s.event_id)
`
}
