package write

import (
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/eventdom"
	"github.com/freQuensy23-coder/Tank/internal/rows"
)

const fastWindow = 2 * time.Hour

func classes() []rows.EventClass {
	return []rows.EventClass{rows.ClassLow, rows.ClassMaterial, rows.ClassMajor, rows.ClassShock}
}

func levelName(class *rows.EventClass) string {
	if class == nil {
		return ""
	}
	return class.Name()
}

func higher(class rows.EventClass, than *rows.EventClass) bool {
	return than == nil || slices.Index(classes(), class) > slices.Index(classes(), *than)
}

func (s *Set) graded(event rows.Event, class rows.EventClass, now time.Time) (rows.Event, []string) {
	event.Class = &class
	if class != rows.ClassMajor && class != rows.ClassShock {
		return event, nil
	}
	if event.MajorAt == nil {
		event.MajorAt = &now
	}
	entities := make([]string, len(event.Entities))
	for i, entity := range event.Entities {
		entities[i] = entity.EntityID
	}
	return event, s.registry.officialSources(entities, s.concerned(event))
}

func (s *Set) concerned(event rows.Event) []string {
	mentioned := eventdom.Mentioned(event)
	given := make([]any, len(mentioned))
	for i, token := range mentioned {
		given[i] = token
	}
	var tokens []string
	for _, value := range s.Identity.ResolveTokens(given, event.Statement) {
		if token, ok := value.(string); ok {
			tokens = append(tokens, token)
		}
	}
	return tokens
}
