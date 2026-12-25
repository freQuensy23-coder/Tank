package cli

import (
	"context"
	"strings"

	"github.com/spf13/cobra"

	"github.com/freQuensy23-coder/Tank/internal/app"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/marketdb"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/serve"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

func (p *program) serve() *cobra.Command {
	return command("serve", "Run one durable service process until SIGINT/SIGTERM.", func(ctx context.Context, _ []string) error {
		a, err := p.load()
		if err != nil {
			return err
		}
		defer a.Close()
		if err := serve.Run(ctx, a); err != nil {
			return err
		}
		return p.print(record.Record{"status": "stopped"})
	})
}

func (p *program) healthcheck() *cobra.Command {
	return command("healthcheck", "Exit 0 while a tank serve process holds its lock on the database.",
		func(ctx context.Context, _ []string) error {
			return p.connected(ctx, false, func(a *app.App) (any, error) {
				running, err := serve.Running(ctx, a.Store)
				if err == nil && !running {
					err = fault.Runtime("No tank serve process holds the lock %s", serve.Lock)
				}
				if err != nil {
					return nil, err
				}
				return record.Record{"status": "running"}, nil
			})
		})
}

func (p *program) db() *cobra.Command {
	return parent("db", "Database schema management.", p.dbScript(), p.dbClickHouse())
}

func (p *program) dbScript() *cobra.Command {
	var applied string
	made := command("script", "Print the pending PostgreSQL migrations as one script.", func(context.Context, []string) error {
		known := strings.FieldsFunc(applied, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' })
		script, err := store.MigrationScript(known)
		if err != nil {
			return err
		}
		_, err = p.stdout.Write([]byte(script))
		return err
	})
	made.Flags().StringVar(&applied, "applied", "", "Versions in tank.schema_migrations, separated by commas; empty for a new database.")
	return made
}

func (p *program) dbClickHouse() *cobra.Command {
	return command("clickhouse", "Create the ClickHouse market tables, set their retention and check their columns.",
		func(ctx context.Context, _ []string) error {
			a, err := p.load()
			if err != nil {
				return err
			}
			defer a.Close()
			if err := a.OpenClickHouse(); err != nil {
				return err
			}
			database := a.ClickHouse.Database()
			if err := marketdb.Create(ctx, a.ClickHouse, database); err != nil {
				return err
			}
			if err := marketdb.ApplyRetention(ctx, a.ClickHouse); err != nil {
				return err
			}
			if err := marketdb.Check(ctx, a.ClickHouse, database); err != nil {
				return err
			}
			return p.print(record.Record{"status": "clickhouse schema applied"})
		})
}
