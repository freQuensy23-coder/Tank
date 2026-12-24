package inbox

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/telegram"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/testkit/botapi"
	"github.com/freQuensy23-coder/Tank/internal/tgformat"
)

var pieces = []string{
	"word ", "слово ", "🚀", "👨‍👩‍👧 ", "é", "\n", "\n\n", "**bold** ", "*it* ", "`a<b>` ", "```go\nx := 1 < 2\n```\n", "```\n\n\n```\n",
	"> quote\n", "> \n", "- item\n", "1. one\n", "# Head\n", "[link](https://a.b/c?d=1&e=2) ", "[x](#y) ", "[m](javascript:1) ", "~~s~~ ",
	"| a | b |\n|---|---|\n| 1 | 2 |\n", "---\n", "&amp; ", "&lt;b&gt; ", "<b>raw</b> ", "\u200b", "\u00a0", "\t", "**a `b` [c](http://d.e)** ",
	"***x*** ", "https://plain.example/x ", "\\*no\\* ", "**\n", "``` ", strings.Repeat("long", 300), strings.Repeat("🚀", 700), strings.Repeat("\n", 40),
	strings.Repeat("**b** ", 130),
}

func TestTelegramAcceptsEveryPartOfAnAnswer(t *testing.T) {
	bot := botapi.New(t, "7:fake")
	bot.AddChat(botapi.Chat{ID: alertsChat, Name: "alerts"})
	gen, err := config.NewTestGeneration(config.Settings{TelegramToken: "7:fake"}, nil, "test", "test")
	if err != nil {
		t.Fatal(err)
	}
	client, err := telegram.New(telegram.Deps{Gen: gen, Transport: bot.Transport()})
	if err != nil {
		t.Fatal(err)
	}
	send := func(name, source string, parts []tgformat.Chunk) {
		t.Helper()
		for i, part := range parts {
			if _, err := client.SendText(testkit.Context(t), contracts.TextMessage{ChatID: alertsChat, Text: part.Text, Entities: part.Entities}); err != nil {
				seen := bot.Requests("sendMessage")
				t.Errorf("%s: part %d of %d: %s\nsource %.300q\npart %.200q", name, i, len(parts), seen[len(seen)-1].Reason, source, part.Text)
			}
		}
	}
	for seed := range uint64(150) {
		random := rand.New(rand.NewPCG(seed, 1))
		var source strings.Builder
		for range 1 + random.IntN(60) {
			source.WriteString(pieces[random.IntN(len(pieces))])
		}
		send(fmt.Sprintf("answer %d", seed), source.String(), answerParts(source.String(), true))
		send(fmt.Sprintf("failure %d", seed), source.String(), answerParts(source.String(), false))
		if t.Failed() {
			return
		}
	}
}

func TestPartsThatTelegramCallsEmptyAreLeftOut(t *testing.T) {
	for source, want := range map[string]string{
		"---\n" + strings.Repeat("**b** ", 130): "b b",
		"> " + strings.Repeat("слово ", 1200):   "сло",
		"\u200b":           tgformat.EmptyText,
		" \u200b\n\ufeff ": tgformat.EmptyText,
	} {
		if parts := answerParts(source, true); !strings.HasPrefix(parts[0].Text, want) {
			t.Errorf("%.20q: the first of %d parts is %.40q", source, len(parts), parts[0].Text)
		}
	}
	if parts := answerParts("\u200b", false); parts[0].Text != tgformat.EmptyText {
		t.Errorf("a failure without visible text: %q", parts[0].Text)
	}
}
