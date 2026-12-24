package compare

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
)

func TestScratchRefusesOtherDatabases(t *testing.T) {
	for given, want := range map[string]string{
		"":                                   "The administrator URL is not a PostgreSQL URL",
		"http://127.0.0.1/tank_test":         "The administrator URL is not a PostgreSQL URL",
		"postgresql://127.0.0.1:1/tank":      "The administrator URL must name a dedicated tank_test* database",
		"postgresql://127.0.0.1:1/tank_test": "The scratch PostgreSQL server cannot be reached",
	} {
		if _, _, err := Scratch(t.Context(), given); err == nil || err.Error() != want {
			t.Errorf("%q: %v", given, err)
		}
	}
}

func TestMessengerSendsNothingElse(t *testing.T) {
	m := &messenger{}
	first, err := m.SendText(t.Context(), contracts.TextMessage{})
	second, again := m.SendRich(t.Context(), alertsChat, json.RawMessage(`{"blocks":[]}`), &first.MessageID)
	if err != nil || again != nil || first.MessageID != 1 || second.MessageID != 2 {
		t.Errorf("messages %+v %v, %+v %v", first, err, second, again)
	}
	if kept := m.sent[1]; kept["chat"] != "-1001" || kept["reply_to"] != int64(1) || kept["n"] != int64(2) {
		t.Errorf("kept %v", kept)
	}
	if _, err := m.SendRich(t.Context(), alertsChat, json.RawMessage(`{`), nil); err == nil {
		t.Error("a broken message was kept")
	}
	for name, call := range map[string]func(context.Context) error{
		"document": func(ctx context.Context) error { _, err := m.SendDocument(ctx, contracts.FileMessage{}); return err },
		"photo":    func(ctx context.Context) error { _, err := m.SendPhoto(ctx, contracts.FileMessage{}); return err },
		"edit":     func(ctx context.Context) error { return m.EditText(ctx, 1, 1, "") },
		"chat":     func(ctx context.Context) error { _, err := m.Chat(ctx, ""); return err },
		"updates":  func(ctx context.Context) error { _, err := m.GetUpdates(ctx, 0, 0); return err },
		"me":       func(ctx context.Context) error { _, err := m.GetMe(ctx); return err },
		"member":   func(ctx context.Context) error { _, err := m.Member(ctx, 1, 1); return err },
		"callback": func(ctx context.Context) error { return m.AnswerCallback(ctx, "", "", false) },
		"buttons":  func(ctx context.Context) error { return m.ClearButtons(ctx, 1, 1) },
		"typing":   func(ctx context.Context) error { return m.Typing(ctx, 1) },
		"download": func(ctx context.Context) error { _, err := m.Download(ctx, "", 1); return err },
	} {
		if err := call(t.Context()); err == nil || err.Error() != noTransport {
			t.Errorf("%s: %v", name, err)
		}
	}
}
