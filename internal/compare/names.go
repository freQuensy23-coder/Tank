package compare

import (
	"regexp"
	"strings"
)

var identifier = regexp.MustCompile(`\b(?:[A-Z]{3}-[0-9A-HJKMNP-TV-Z]{26}(?:\.[0-9]+)?|web-[0-9a-f]{32}|SES-compare(?:-[0-9]+)?|t\.me/c/1/[0-9]+)\b`)

type names struct {
	forward, backward map[string]string
}

func newNames() *names { return &names{forward: map[string]string{}, backward: map[string]string{}} }

func (n *names) same(old, fresh string) bool {
	known, met := n.forward[old]
	back, used := n.backward[fresh]
	if met || used {
		return met && used && known == fresh && back == old
	}
	n.forward[old], n.backward[fresh] = fresh, old
	return true
}

func (n *names) texts(old, fresh string) bool {
	before, after := identifier.FindAllString(old, -1), identifier.FindAllString(fresh, -1)
	if len(before) == 0 && len(after) == 0 {
		return old == fresh
	}
	if len(before) != len(after) || blanked(old) != blanked(fresh) {
		return false
	}
	for i := range before {
		if !n.same(before[i], after[i]) {
			return false
		}
	}
	return true
}

func blanked(text string) string { return identifier.ReplaceAllString(text, "@") }

func identifierKey(key string) bool {
	single := strings.TrimSuffix(strings.TrimSuffix(key, "s"), "_id")
	switch single {
	case "event", "item", "reading", "observation", "obs", "fact", "claim", "analysis", "mta", "dec", "watch", "cond",
		"condition", "call", "edge", "alert", "ems", "outlook", "out", "session":
		return strings.HasSuffix(strings.TrimSuffix(key, "s"), "_id")
	}
	return key == "duplicate_of" || key == "merged_into"
}
