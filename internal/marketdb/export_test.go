package marketdb

import (
	"context"
	"os"

	"github.com/freQuensy23-coder/Tank/internal/clickhouse"
)

func ApplyRetentionScript(ctx context.Context, ch *clickhouse.Client, script string) error {
	return applyRetention(ctx, ch, script)
}

func RunFile(ctx context.Context, ch *clickhouse.Client, path string) error {
	script, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	for _, statement := range statements(string(script)) {
		if err := ch.Exec(ctx, statement, nil); err != nil {
			return err
		}
	}
	return nil
}
