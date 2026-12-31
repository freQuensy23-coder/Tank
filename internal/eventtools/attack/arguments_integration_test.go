//go:build integration

package attack_test

import (
	"fmt"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/testkit"
)

const (
	page      = "https://example.org/fees"
	sheetText = `# World

## Executive summary

The token pays for access to the network.

## Economics

Fees of the network buy the token.
`
)

func alert(text string) string {
	return fmt.Sprintf(`{"decision": "SEND", "text": %q, "source_url": "https://example.org/launch",
"reason": "The release is official.", "statement": "Protocol launched", "token_ids": [%q]}`, text, token)
}

func silence() string {
	return `{"decision": "DO_NOT_SEND", "reason": "Same facts.", "statement": "Protocol launched"}`
}

func sameStory(eventID string) string {
	return `{"decision": "DO_NOT_SEND", "reason": "Same facts.", "statement": "Protocol launched", "same_story_as": "` + eventID + `"}`
}

func milestone(name string, due time.Time) string {
	return fmt.Sprintf(`{"milestone": %q, "due_at": %q, "source_id": "S14"}`, name, due.Format(time.RFC3339))
}

func proposal() string {
	text := strings.ReplaceAll(strings.Replace(sheetText, "pays for access", "pays for the access", 1), "\n", `\n`)
	return `{"token_id": "` + token + `", "updated_markdown": "` + text + `", "reason": "The release changes the access.",
"evidence_urls": ["` + page + `"]}`
}

func every() map[string]string {
	return map[string]string{
		"get_item":                   `{"item_id": "ITM-00000000000000000000000050"}`,
		"search_tank_items":          `{"query": "Protocol"}`,
		"list_open_events":           `{}`,
		"get_event":                  `{}`,
		"get_registry":               `{"token_id": "` + token + `"}`,
		"get_token_facts":            `{"token_id": "` + token + `"}`,
		"web_search":                 `{"query": "World"}`,
		"fetch_page":                 `{"url": "https://example.org/page"}`,
		"decide":                     alert("Protocol launched."),
		"get_market_truth":           `{"token_ids": ["` + token + `"], "public_at": "2026-12-23T10:00:00Z"}`,
		"schedule_milestone":         milestone("Vote", testkit.Now().Add(6*time.Hour)),
		"send_telegram_file":         `{"filename": "report.pdf"}`,
		"propose_token_context_edit": proposal(),
	}
}
