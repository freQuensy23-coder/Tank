//go:build integration

package outbox

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/entryerrors"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/testkit"
	"github.com/freQuensy23-coder/Tank/internal/testkit/botapi"
	"github.com/freQuensy23-coder/Tank/internal/tokensheet"
)

func TestTelegramTakesTheLargestMessages(t *testing.T) {
	w := newWorld(t)
	bot := botapi.New(t, botToken)
	bot.AddChat(botapi.Chat{ID: alertsChat, Name: "alerts"})
	bot.AddChat(botapi.Chat{ID: opsChat, Name: "ops"})
	w.restart(func(contracts.TelegramClient) contracts.TelegramClient { return telegramOver(t, bot.Transport()) })
	w.TokenSheets = &tokensheet.Service{}
	question := bot.Say(alertsChat, 1, 0, botapi.Object{"text": "question"})

	var ids []int64
	names := []string{
		`a "quoted" \ name.csv`, "отчёт за день.csv", "\U0001F680\U0001F680.txt", "a;b=c%20d&e.txt", "line\nbreak\r.txt", ".hidden", strings.Repeat("д", 200) + ".pdf",
	}
	for i, name := range names {
		path := filepath.Join(t.TempDir(), "file")
		data := []byte(fmt.Sprint("content ", i))
		if i == 0 {
			data = slices.Repeat([]byte{0, '\r', '\n', '-'}, botapi.MostUpload/4)
		}
		must(t, os.WriteFile(path, data, 0o600))
		ids = append(ids, w.queue(contracts.OutMessage{
			Kind: rows.TelegramFile, Key: fmt.Sprint("file:S1:", i), ChatID: alertsChat, ReplyTo: &question,
			Content: rows.FileContent{Path: path, Filename: name, MIME: "text/plain", Caption: strings.Repeat("\U0001F680<&", 700)[i:]},
		}))
	}
	var errs []contracts.EntryError
	for i := range 60 {
		errs = append(errs, contracts.EntryError{
			EntryIndex: &i, Reason: strings.Repeat("<&>\"", 60) + fmt.Sprint(i), Error: "ValueError",
			Entry: record.Record{"title": "<b>" + strings.Repeat("д", 900), "link": "https://example.org/<&>"},
		})
	}
	for _, count := range []int{1, 2, 60} {
		message := entryerrors.Notice{
			SourceID: "S21", SourceName: "Name <&>", FeedURL: "https://example.org/?a=1&b=" + strings.Repeat("%20", 170), SeenAt: w.clock.Now(), Errors: errs[:count],
		}.Message()
		content := rows.NoticeContent{Text: message.Text}
		if message.Document != nil {
			content.Document, content.Filename = &message.Document.Text, message.Document.Filename
		}
		ids = append(ids, w.queue(contracts.OutMessage{Kind: rows.TelegramNotice, Key: fmt.Sprint("entry-errors:", count), ChatID: opsChat, Content: content}))
	}
	for i, change := range []struct{ before, after, reason string }{
		{"", "", ""},
		{"same", "same", " \n "},
		{"", strings.Repeat(strings.Repeat("Ж<&>", 27)+"\n", 356), strings.Repeat("\U0001F680", 400)},
		{strings.Repeat("a\tb\x01\x02\ufffe\uffff\n", 170), strings.Repeat("\U0001F680 漢字 \u202e\n", 170), "<b>&"},
	} {
		w.execute(`INSERT INTO tank.token_sheets (token_id, base_revision, revision, status, markdown, created_at) VALUES ($1, $2, $3, 'APPROVED', $4, now())`,
			"uniswap:UNI", i*2, i*2+1, change.before)
		w.execute(`INSERT INTO tank.token_sheets (token_id, base_revision, status, markdown, reason, created_at) VALUES ($1, $2, 'PROPOSED', $3, $4, now())`,
			"uniswap:UNI", i*2+1, change.after, change.reason)
		sheet := w.query(`SELECT max(sheet_id)::text FROM tank.token_sheets`)
		var id int64
		_, err := fmt.Sscan(sheet, &id)
		must(t, err)
		ids = append(ids, w.queue(contracts.OutMessage{Kind: rows.TelegramSheetProposal, Key: "sheet:" + sheet, ChatID: opsChat, SheetID: id}))
	}
	w.run()
	testkit.Eventually(t, 3*time.Minute, func() bool {
		w.clock.Advance(time.Second)
		w.Wake()
		return w.query(`SELECT count(*)::text FROM tank.telegram_messages WHERE direction = 'OUT' AND status = 'PENDING'`) == "0"
	})
	for _, id := range ids {
		if got := w.row(id); got.Status != rows.TelegramSent {
			t.Errorf("%s: %s", got.DedupKey, w.status(id))
		}
	}
	for _, r := range bot.Requests("") {
		if r.Status != 200 {
			t.Errorf("%s: %d %s", r.Method, r.Status, r.Reason)
		}
	}
	shown := []string{}
	for _, m := range bot.Messages(alertsChat) {
		if m.ReplyTo == question {
			shown = append(shown, m.Filename)
		}
	}
	same(t, len(shown), len(names))
}
