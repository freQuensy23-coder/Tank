package tgformat

import (
	"os"
	"reflect"
	"strings"
	"testing"
	"unicode/utf16"
)

func joined(parts []Chunk) string { return strings.Join(texts(parts), "") }

func entityText(t *testing.T, part Chunk, entity Entity) string {
	t.Helper()
	units := utf16.Encode([]rune(part.Text))
	if entity.Offset < 0 || entity.Length <= 0 || entity.Offset+entity.Length > len(units) {
		t.Fatalf("entity %+v is outside %q", entity, part.Text)
	}
	text := string(utf16.Decode(units[entity.Offset : entity.Offset+entity.Length]))
	if strings.ContainsRune(text, '\ufffd') {
		t.Fatalf("entity %+v cuts a surrogate pair", entity)
	}
	return text
}

func spans(t *testing.T, parts []Chunk, kind string) []string {
	t.Helper()
	var out []string
	for _, part := range parts {
		for _, entity := range part.Entities {
			if entity.Type == kind {
				out = append(out, entityText(t, part, entity))
			}
		}
	}
	return out
}

func checkLimits(t *testing.T, parts []Chunk) {
	t.Helper()
	if len(parts) < 2 {
		t.Fatalf("want several parts, got %d", len(parts))
	}
	for _, part := range parts {
		if size := UTF16Len(part.Text); size == 0 || size > MessageLimit {
			t.Errorf("part of %d units", size)
		}
	}
}

func TestPort_test_exact_near_answer_preserves_text_and_utf16_bold_entities(t *testing.T) {
	source, err := os.ReadFile("testdata/telegram-near-answer.md")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"not about gifts or airdrops", "smart-contract owners", "Before:", "30% rebate", "After the upgrade activates:", "0%",
		"It does not itself increase users’ gas prices or prohibit future rewards, giveaways, or airdrops.",
		"the software has been released, but the change is not yet confirmed active on mainnet.",
	}
	for _, prefix := range []string{"", "🚀 "} {
		markdown := prefix + string(source)
		parts := MarkdownChunks(markdown, MessageLimit)
		if len(parts) != 1 || parts[0].Text != strings.ReplaceAll(markdown, "**", "") {
			t.Fatalf("text changed: %q", texts(parts))
		}
		if got := spans(t, parts, "bold"); !reflect.DeepEqual(got, want) {
			t.Errorf("bold %q", got)
		}
	}
}

func TestPort_test_long_bold_answer_preserves_all_text_and_entities_across_chunks(t *testing.T) {
	bold := strings.TrimRight(strings.Repeat("NEAR 30% → 0%; contract’s gas. 🚀 ", 300), " ")
	parts := MarkdownChunks("🚀 **"+bold+"**", MessageLimit)
	checkLimits(t, parts)
	if joined(parts) != "🚀 "+bold || strings.Join(spans(t, parts, "bold"), "") != bold {
		t.Error("text or bold spans were lost")
	}
}

func TestPort_test_answers_stay_literal(t *testing.T) {
	for _, markdown := range []string{
		"$NEAR and $ETH", "$NEAR/$ETH", "Watch $NEAR and $ETH before trading.", "🚀 $NEAR and $ETH; fees stay $5 to $10.",
		"Before.\n\n<div>important</div>\n\nAfter.", "Before <span>important</span> after.",
		"Before <b>important</b> and <i>still important</i> after.",
		"unclosed **bold and `tick snake_case 2 * 3", "Fees went from $5 to $10 for $UNI",
		"**Keep** this diagram: ![important](https://example.org/chart.png).",
		"Contact [the incident owner](mailto:ops@example.org).",
		"🚀 Contact [**the incident owner**](mailto:ops@example.org?subject=NEAR).",
	} {
		if got := MarkdownChunks(markdown, MessageLimit); !reflect.DeepEqual(got, []Chunk{{Text: markdown, Entities: []Entity{}}}) {
			t.Errorf("%q became %+v", markdown, got)
		}
	}
}

func TestPort_test_long_fenced_code_preserves_literal_content_bytes_across_chunks(t *testing.T) {
	content := strings.Repeat("  value = '**literal**'; ticker = '$NEAR'; html = '<div>🚀</div>'  \n\n", 160) + "last = 'C# and a**b'"
	parts := MarkdownChunks("```python\n"+content+"\n```", MessageLimit)
	checkLimits(t, parts)
	if joined(parts) != content || strings.Join(spans(t, parts, "pre"), "") != content {
		t.Error("code changed")
	}
	for _, part := range parts {
		for _, entity := range part.Entities {
			if entity.Language == nil || *entity.Language != "python" {
				t.Errorf("language %v", entity.Language)
			}
		}
	}
}

func TestPort_test_emoji_only_bold_chunks_do_not_split_utf16_surrogate_pairs(t *testing.T) {
	for _, prefix := range []string{"", "a"} {
		content := prefix + strings.Repeat("🚀", 5000)
		parts := MarkdownChunks("**"+content+"**", MessageLimit)
		checkLimits(t, parts)
		if joined(parts) != content || !reflect.DeepEqual(spans(t, parts, "bold"), texts(parts)) {
			t.Error("bold emoji text changed")
		}
	}
}

func TestPort_test_chunks_respect_telegram_utf16_length(t *testing.T) {
	parts := PlainChunks(strings.Repeat("😀", 5000), MessageLimit)
	checkLimits(t, parts)
	if len(parts) != 3 {
		t.Errorf("%d parts", len(parts))
	}
}

func TestPort_test_unconvertible_markdown_is_sent_as_plain_chunks(t *testing.T) {
	const markdown = "**keep** watching"
	want := []Chunk{{Text: markdown, Entities: []Entity{}}}
	for name, convert := range map[string]converter{
		"refused": func(string) ([]uint16, []Entity, bool) { return nil, nil, false },
		"blank":   func(string) ([]uint16, []Entity, bool) { return []uint16{' ', '\n'}, nil, true },
		"panic":   func(string) ([]uint16, []Entity, bool) { panic("parser failure") },
	} {
		if got := markdownChunks(markdown, MessageLimit, convert, headingPoint); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestBrokenUTF8IsSentAsPlainText(t *testing.T) {
	const markdown = "**a\xff**"
	if got := texts(MarkdownChunks(markdown, MessageLimit)); !reflect.DeepEqual(got, []string{markdown}) {
		t.Errorf("%q", got)
	}
}

func TestAHeadingStaysWithItsText(t *testing.T) {
	filler := strings.TrimSuffix(strings.Repeat("Line of text.\n", 10), "\n")
	for name, c := range map[string]struct{ markdown, second string }{
		"a heading":         {filler + "\n\n**VERDICT**\nImportant, because the text goes on.", "VERDICT\nImportant, because the text goes on."},
		"two headings":      {filler + "\n\n**MORE**\n\n**1. Who?**\nNobody at all, says the text.", "MORE\n\n1. Who?\nNobody at all, says the text."},
		"a long paragraph":  {"**MORE**\n" + strings.TrimSpace(strings.Repeat("слово ", 30)), strings.TrimSpace(strings.Repeat("слово ", 5))},
		"bold inside":       {filler + "\nIt is **bold**\nImportant, because the text goes on.", "Important, because the text goes on."},
		"nothing but heads": {strings.TrimSuffix(strings.Repeat("**Head**\n", 20), "\n"), strings.TrimSuffix(strings.Repeat("Head\n", 2), "\n")},
	} {
		limit := UTF16Len(filler) + 20
		if name == "nothing but heads" {
			limit = 90
		}
		parts := MarkdownChunks(c.markdown, limit)
		if len(parts) != 2 || parts[1].Text != c.second || joined(parts) != strings.ReplaceAll(c.markdown, "**", "") {
			t.Errorf("%s: %q", name, texts(parts))
		}
	}
}
