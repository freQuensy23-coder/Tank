package tokensheet

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pytext"
)

const (
	maxMarkdownBytes   = 180_000
	maxReasonLength    = 240
	maxAutomaticGrowth = 1_000
	longestTitle       = 80

	byteOrderMark = "\ufeff"
	growingEdit   = "Automatic edits must replace outdated facts, not append new blocks"
)

var (
	headingLine = regexp.MustCompile(`^#{1,6} `)
	sentenceEnd = regexp.MustCompile(`[.!?](?: |$)`)
)

func checkMarkdown(markdown string) error {
	if len(markdown) > maxMarkdownBytes || !utf8.ValidString(markdown) {
		return fault.Value("Token context must be UTF-8 Markdown under 180 KB")
	}
	if strings.Contains(markdown, "\x00") {
		return fault.Value("Token context cannot contain NUL")
	}
	return nil
}

func headings(markdown string) []string {
	found := []string{}
	for _, line := range pytext.SplitLines(markdown) {
		title := pytext.Strip(strings.TrimPrefix(pytext.Strip(line), byteOrderMark))
		if headingLine.MatchString(line) || plainTitle(line, title) {
			found = append(found, title)
		}
	}
	return found
}

func plainTitle(line, title string) bool {
	length := pytext.Len(title)
	if length < 2 || length > longestTitle || line != pytext.LStrip(line) {
		return false
	}
	for _, bullet := range []string{"*", "-", "•"} {
		if strings.HasPrefix(title, bullet) {
			return false
		}
	}
	return !strings.ContainsAny(title[len(title)-1:], ".:;,")
}

func checkAutomaticEdit(before, after string) error {
	if !slices.Equal(headings(before), headings(after)) {
		return fault.Value("Automatic edits cannot add, remove or rename Markdown sections")
	}
	removed, added := 0, 0
	for _, code := range pytext.Opcodes(pytext.SplitLines(before), pytext.SplitLines(after)) {
		if code.Tag == "equal" {
			continue
		}
		removed += code.I2 - code.I1
		added += code.J2 - code.J1
		if code.J2-code.J1 > code.I2-code.I1 {
			return fault.Value(growingEdit)
		}
	}
	if removed == 0 || added == 0 {
		return fault.Value(growingEdit)
	}
	if pytext.Len(after)-pytext.Len(before) > maxAutomaticGrowth {
		return fault.Value("Automatic edits can add at most %d characters of text", maxAutomaticGrowth)
	}
	return nil
}

func reasonSentence(reason string) (string, error) {
	reason = pytext.CollapseSpace(reason)
	if reason == "" || pytext.Len(reason) > maxReasonLength {
		return "", fault.Value("Give one concise sentence explaining why the facts changed")
	}
	if len(sentenceEnd.FindAllString(reason, -1)) > 1 {
		return "", fault.Value("The Ops explanation must contain at most one sentence")
	}
	return reason, nil
}
