package cli

import (
	"context"
	"io/fs"
	"os"
	"regexp"
	"slices"

	"github.com/spf13/cobra"

	"github.com/freQuensy23-coder/Tank/internal/app"
	"github.com/freQuensy23-coder/Tank/internal/calibration"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/pipeline"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/replay"
	"github.com/freQuensy23-coder/Tank/internal/store"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const mostItems = 10000

var bundleSum = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (p *program) sources() *cobra.Command {
	var probe, accounts, apply bool
	check := command("check", "Check configured source coverage.", func(ctx context.Context, _ []string) error {
		return p.opened(ctx, func(a *app.App) (any, error) {
			s, err := a.SourceCommands(ctx)
			if err != nil {
				return nil, err
			}
			found, err := s.Check(ctx, probe, accounts)
			if err != nil {
				return nil, err
			}
			return found, nil
		})
	})
	check.Flags().BoolVar(&probe, "probe", false, "Probe configured feed endpoints without ingestion.")
	check.Flags().BoolVar(&accounts, "accounts", false, "Check configured X account identities.")
	recapture := command("recapture SOURCE_ID EXTERNAL_IDS...",
		"Let the next poll ingest entries that a feed checkpoint skipped as duplicates. Dry run unless --apply.",
		func(ctx context.Context, args []string) error {
			return p.opened(ctx, func(a *app.App) (any, error) {
				s, err := a.SourceCommands(ctx)
				if err != nil {
					return nil, err
				}
				return some(s.Recapture(ctx, args[0], args[1:], apply))
			})
		})
	recapture.Flags().BoolVar(&apply, "apply", false, "Release the listed entries; without it the command only lists them.")
	report := command("read-report", "What the polls of each source read lately.", func(ctx context.Context, _ []string) error {
		return p.opened(ctx, func(a *app.App) (any, error) {
			s, err := a.SourceCommands(ctx)
			if err != nil {
				return nil, err
			}
			return some(s.ReadReport(ctx))
		})
	})
	return parent("sources", "Check configured source coverage.", check, recapture, report)
}

func some(found record.Record, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return found, nil
}

func (p *program) coverage() *cobra.Command {
	return command("coverage", "Market data coverage of every instrument.", func(ctx context.Context, _ []string) error {
		return p.opened(ctx, func(a *app.App) (any, error) {
			s, err := a.Market()
			if err != nil {
				return nil, err
			}
			return some(s.Coverage(ctx))
		})
	})
}

func (p *program) reaction() *cobra.Command {
	var token string
	made := command("reaction EVENT_ID", "Measure how the market moved around an event.", func(ctx context.Context, args []string) error {
		return p.opened(ctx, func(a *app.App) (any, error) {
			s, done, err := a.Reaction()
			if err != nil {
				return nil, err
			}
			defer done()
			found, err := s.Measure(ctx, args[0], token)
			if err != nil {
				return nil, err
			}
			return found, nil
		})
	})
	made.Flags().StringVar(&token, "token-id", "", "Only this token.")
	return made
}

func (p *program) reanalyse() *cobra.Command {
	var ids []string
	var limit int
	var apply bool
	made := command("reanalyse", "Give items whose analysis ended without an outcome a fresh analysis in a fresh session. Dry run unless --apply.",
		func(ctx context.Context, _ []string) error {
			if err := between("limit", limit, 1, mostItems); err != nil {
				return err
			}
			return p.opened(ctx, func(a *app.App) (any, error) { return reanalyse(ctx, a, ids, limit, apply) })
		})
	made.Flags().StringArrayVar(&ids, "item-id", nil, "Only these source items; repeat for several.")
	made.Flags().IntVar(&limit, "limit", 100, "Most items of one run.")
	made.Flags().BoolVar(&apply, "apply", false, "Queue the listed items; without it the command only lists them.")
	return made
}

func reanalyse(ctx context.Context, a *app.App, ids []string, limit int, apply bool) (any, error) {
	found, err := pipeline.UnfinishedItems(ctx, a.Store, ids, limit)
	if err != nil {
		return nil, err
	}
	var work *pipeline.Pipeline
	if apply {
		if work, err = a.Reanalysis(ctx); err != nil {
			return nil, err
		}
	}
	listed := make([]any, 0, len(found))
	for _, item := range found {
		row := record.Object{
			{Key: "item_id", Value: item.ItemID}, {Key: "outcome", Value: item.Outcome},
			{Key: "observed_at", Value: timeprec.ISO(item.ObservedAt)}, {Key: "reanalysis_attempt", Value: item.Number},
		}
		if apply {
			var queued bool
			if err := a.Store.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
				made, err := work.Reanalyse(ctx, tx, item.ItemID, "reanalyse")
				queued = made.Number > 0
				return err
			}); err != nil {
				return nil, err
			}
			row = row.Set("queued", queued)
		}
		listed = append(listed, row)
	}
	return record.Object{{Key: "apply", Value: apply}, {Key: "count", Value: len(listed)}, {Key: "items", Value: listed}}, nil
}

func (p *program) tokenContext() *cobra.Command {
	status := command("status", "List the revision of every token sheet.", func(ctx context.Context, _ []string) error {
		return p.connected(ctx, false, func(a *app.App) (any, error) {
			sheets, err := a.TokenSheets()
			if err != nil {
				return nil, err
			}
			revisions, err := sheets.Revisions(ctx, a.Store)
			if err != nil {
				return nil, err
			}
			tokens := make([]string, 0, len(revisions))
			for token := range revisions {
				tokens = append(tokens, token)
			}
			slices.Sort(tokens)
			listed := make([]any, 0, len(tokens))
			for _, token := range tokens {
				current, err := sheets.Current(ctx, a.Store, token)
				if err != nil {
					return nil, err
				}
				listed = append(listed, record.Object{
					{Key: "token_id", Value: token}, {Key: "revision", Value: revisions[token]},
					{Key: "populated", Value: current != nil && current.Markdown != ""},
				})
			}
			return listed, nil
		})
	})
	load := command("import TOKEN_ID FILE", "Store a Markdown file as the next revision of a token sheet.", func(ctx context.Context, args []string) error {
		text, err := os.ReadFile(args[1])
		if err != nil {
			return usage("Invalid value for 'FILE': File '%s' does not exist.", args[1])
		}
		return p.connected(ctx, false, func(a *app.App) (any, error) {
			sheets, err := a.TokenSheets()
			if err != nil {
				return nil, err
			}
			stored, err := sheets.Import(ctx, args[0], string(text), a.Clock.Now())
			if err != nil {
				return nil, err
			}
			return record.Object{{Key: "token_id", Value: args[0]}, {Key: "revision", Value: stored.Revision}}, nil
		})
	})
	return parent("token-context", "Inspect the PostgreSQL token research knowledge base.", status, load)
}

func (p *program) replay() *cobra.Command {
	var database, name string
	made := command("replay CASE", "Replay a case file, or an evidence bundle named by its SHA-256, on a separate empty database.",
		func(ctx context.Context, args []string) error {
			if database == "" {
				return usage("Missing option '--database-url'.")
			}
			mode, err := replay.ParseMode(name)
			if err != nil {
				return usage("Invalid value for '--mode': '%s' is not one of 'fresh-session', 'captured-tools'.", name)
			}
			a, err := p.load()
			if err != nil {
				return err
			}
			defer a.Close()
			if err := replay.CheckDatabaseURL(database, a.Gen.Settings().DatabaseURL.Reveal()); err != nil {
				return err
			}
			c, frozen, err := readCase(a, args[0])
			if err != nil {
				return err
			}
			if err := a.OpenClickHouse(); err != nil {
				return err
			}
			report, err := a.Replay(ctx, c, mode, database)
			if err != nil {
				return err
			}
			path, err := report.Save(replay.Folder(a.Gen), c)
			if err != nil {
				return err
			}
			shown := report.Record()
			shown["saved_to"] = path
			if frozen != nil {
				if shown["reproduced"], err = replay.Reproduced(frozen, report); err != nil {
					return err
				}
			}
			if err := p.print(shown); err != nil {
				return err
			}
			if report.Status != replay.Completed {
				return errNotReady
			}
			return nil
		})
	made.Flags().StringVar(&database, "database-url", "", "Dedicated empty replay database, distinct from production.")
	made.Flags().StringVar(&name, "mode", "fresh-session", "fresh-session or captured-tools.")
	return made
}

func readCase(a *app.App, name string) (*replay.Case, record.Record, error) {
	if bundleSum.MatchString(name) {
		return replay.LoadBundle(replay.Folder(a.Gen), name)
	}
	raw, err := os.ReadFile(name)
	if err != nil {
		return nil, nil, fault.Wrap(fault.FileNotFoundError, err, "The replay case cannot be read")
	}
	c, err := replay.Load(raw)
	return c, nil, err
}

func (p *program) calibrate() *cobra.Command {
	var folder string
	made := command("calibrate INPUT_PATH", "Score >=200 frozen labeled news items with Decision-1 and propose measured cutoffs.",
		func(ctx context.Context, args []string) error {
			if folder == "" {
				return usage("Missing option '--output-dir'.")
			}
			if info, err := os.Stat(args[0]); err != nil || info.Mode()&fs.ModeDir != 0 {
				return usage("Invalid value for 'INPUT_PATH': File '%s' does not exist.", args[0])
			}
			a, err := p.load()
			if err != nil {
				return err
			}
			s, err := a.Calibration()
			if err != nil {
				return err
			}
			result, err := s.Run(ctx, args[0], folder)
			if err != nil {
				return fault.Runtime("%s", calibration.Message(err))
			}
			return p.print(calibration.Summary(result))
		})
	made.Flags().StringVar(&folder, "output-dir", "", "Folder of the results.")
	return made
}
