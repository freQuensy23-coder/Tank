package cli

import (
	"context"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/freQuensy23-coder/Tank/internal/app"
	"github.com/freQuensy23-coder/Tank/internal/cutover"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/marketdb"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/serve"
	"github.com/freQuensy23-coder/Tank/internal/store"
)

func (p *program) serve() *cobra.Command {
	var hold bool
	made := command("serve", "Run one durable service process until SIGINT/SIGTERM.", func(ctx context.Context, _ []string) error {
		a, err := p.load()
		if err != nil {
			return err
		}
		defer a.Close()
		if err := serve.Run(ctx, a, hold); err != nil {
			return err
		}
		return p.print(record.Record{"status": "stopped"})
	})
	made.Flags().BoolVar(&hold, "hold", false, "Start no agent turn, send nothing to Telegram and ask it for no updates.")
	return made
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
		var known []string
		for _, version := range strings.FieldsFunc(applied, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' }) {
			known = append(known, version)
		}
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

func chatFlag(made *cobra.Command) *[]string {
	return made.Flags().StringArray("chat", nil, "NAME=ID of a Telegram chat that old rows name by text; repeat for several.")
}

func (p *program) cutover() *cobra.Command {
	step := func(name, short string, run func(ctx context.Context, c *cutover.Cutover) (any, error)) *cobra.Command {
		var chats *[]string
		made := command(name, short, func(ctx context.Context, _ []string) error {
			names, err := cutover.ParseChats(*chats)
			if err != nil {
				return usage("%s", err.Error())
			}
			a, err := p.load()
			if err != nil {
				return err
			}
			c, err := a.Cutover(names)
			if err != nil {
				return err
			}
			return p.show(run(ctx, c))
		})
		chats = chatFlag(made)
		return made
	}
	return parent("cutover", "Convert the databases of the Python service, once, and back.",
		step("check", "List what the conversion would refuse or leave out. Writes nothing.",
			func(ctx context.Context, c *cutover.Cutover) (any, error) { return c.Check(ctx) }),
		p.cutoverMarket(),
		step("pg", "Convert PostgreSQL.", func(ctx context.Context, c *cutover.Cutover) (any, error) { return c.PG(ctx) }),
		p.cutoverVerify(),
		step("back", "Give the work that this version settled back to the old one.",
			func(ctx context.Context, c *cutover.Cutover) (any, error) { return c.Back(ctx) }))
}

func (p *program) cutoverMarket() *cobra.Command {
	var revert bool
	var chunk uint64
	made := command("ch", "Convert ClickHouse.", func(ctx context.Context, _ []string) error {
		a, err := p.load()
		if err != nil {
			return err
		}
		defer a.Close()
		if err := a.OpenClickHouse(); err != nil {
			return err
		}
		c, err := a.MarketCutover(chunk)
		if err != nil {
			return err
		}
		if revert {
			return p.show(c.Revert(ctx))
		}
		return p.show(c.Convert(ctx))
	})
	made.Flags().BoolVar(&revert, "revert", false, "Give the old tables their names back.")
	made.Flags().Uint64Var(&chunk, "chunk-rows", 0, "Rows copied by one insert; 0 for the default.")
	return made
}

func (p *program) cutoverVerify() *cobra.Command {
	var chats *[]string
	made := command("verify", "Compare both new databases with the old ones.", func(ctx context.Context, _ []string) error {
		names, err := cutover.ParseChats(*chats)
		if err != nil {
			return usage("%s", err.Error())
		}
		a, err := p.load()
		if err != nil {
			return err
		}
		defer a.Close()
		if err := a.OpenClickHouse(); err != nil {
			return err
		}
		c, err := a.Cutover(names)
		if err != nil {
			return err
		}
		prices, err := a.MarketCutover(0)
		if err != nil {
			return err
		}
		texts, failed := c.Verify(ctx)
		if failed == nil || len(texts.Faults) > 0 {
			series, problem := prices.Verify(ctx)
			return p.show(map[string]any{"postgres": texts, "clickhouse": series}, first(failed, problem))
		}
		return failed
	})
	chats = chatFlag(made)
	return made
}

func first(problems ...error) error {
	for _, err := range problems {
		if err != nil {
			return err
		}
	}
	return nil
}

func (p *program) sessions() *cobra.Command {
	var from string
	var apply bool
	var chats *[]string
	made := command("import", "Import the exported OpenMA conversations. Dry run unless --apply.", func(ctx context.Context, _ []string) error {
		if from == "" {
			return usage("Missing option '--from'.")
		}
		if info, err := os.Stat(from); err != nil || !info.IsDir() {
			return usage("Invalid value for '--from': Directory '%s' does not exist.", from)
		}
		names, err := cutover.ParseChats(*chats)
		if err != nil {
			return usage("%s", err.Error())
		}
		a, err := p.load()
		if err != nil {
			return err
		}
		importer, err := a.SessionImport(names)
		if err != nil {
			return err
		}
		return p.show(importer.Run(ctx, from, apply))
	})
	made.Flags().StringVar(&from, "from", "", "Folder that the exporter wrote.")
	made.Flags().BoolVar(&apply, "apply", false, "Keep the imported rows.")
	chats = chatFlag(made)
	return parent("sessions", "Conversations of the agent.", made)
}
