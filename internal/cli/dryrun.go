package cli

import (
	"context"
	"errors"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/freQuensy23-coder/Tank/internal/app"
	"github.com/freQuensy23-coder/Tank/internal/dryrun"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const mostCases = 16

type dryRunFiles struct{ server, items, out string }

func (f *dryRunFiles) flags(made *cobra.Command, out string) *cobra.Command {
	made.Flags().StringVar(&f.server, "server-url", "", "PostgreSQL server for development; the command creates and drops its own databases there.")
	made.Flags().StringVar(&f.items, "items", "", "Articles, one JSON object per line.")
	made.Flags().StringVar(&f.out, "out", "", out)
	return made
}

func (f *dryRunFiles) check() error {
	for _, option := range []struct{ name, value string }{{"server-url", f.server}, {"items", f.items}, {"out", f.out}} {
		if option.value == "" {
			return usage("Missing option '--%s'.", option.name)
		}
	}
	return nil
}

func (f *dryRunFiles) articles() ([]dryrun.Item, error) {
	file, err := os.Open(f.items)
	if err != nil {
		return nil, fault.Wrap(fault.FileNotFoundError, err, "The articles cannot be read")
	}
	defer func() { _ = file.Close() }()
	return dryrun.Read(file)
}

func (p *program) dryRun() *cobra.Command {
	return parent("dry-run", "Give past articles to the present flow; nothing is sent.", p.dryRunRoute(), p.dryRunDecide())
}

func (p *program) rehearse(
	files *dryRunFiles, work func(a *app.App, items []dryrun.Item, out io.Writer) (record.Record, error),
) (err error) {
	if err := files.check(); err != nil {
		return err
	}
	items, err := files.articles()
	if err != nil {
		return err
	}
	a, err := p.load()
	if err != nil {
		return err
	}
	defer a.Close()
	if err := a.OpenClickHouse(); err != nil {
		return err
	}
	out, err := os.Create(files.out)
	if err != nil {
		return fault.Wrap(fault.OSError, err, "The result cannot be written")
	}
	shown, err := work(a, items, out)
	if err := errors.Join(err, out.Close()); err != nil {
		return err
	}
	return p.print(shown)
}

func (p *program) dryRunRoute() *cobra.Command {
	var files dryRunFiles
	var scores bool
	made := command("route", "Show which articles become one story. No agent.", func(ctx context.Context, _ []string) error {
		return p.rehearse(&files, func(a *app.App, items []dryrun.Item, out io.Writer) (record.Record, error) {
			routing, err := a.DryRunRoute(ctx, app.DryRunOptions{ServerURL: files.server}, items, scores)
			if err := errors.Join(err, routing.Write(out)); err != nil {
				return nil, err
			}
			return record.Record{"articles": len(routing.Articles), "stories": routing.Stories}, nil
		})
	})
	made.Flags().BoolVar(&scores, "scores", false, "Ask Decision-1; without it every article passes the filter and only candidates are counted.")
	return files.flags(made, "The same articles with their story, candidates, calls and seconds; an input of decide.")
}

func (p *program) dryRunDecide() *cobra.Command {
	var files dryRunFiles
	var parallel int
	var host string
	made := command("decide", "Let the agent decide about every article and list what it would send.", func(ctx context.Context, _ []string) error {
		if err := between("parallel", parallel, 1, mostCases); err != nil {
			return err
		}
		return p.rehearse(&files, func(a *app.App, items []dryrun.Item, out io.Writer) (record.Record, error) {
			outcomes, err := a.DryRunDecide(ctx, app.DryRunOptions{
				ServerURL: files.server, SandboxHost: host, Parallel: parallel,
			}, items)
			if err := errors.Join(err, dryrun.Write(out, outcomes)); err != nil {
				return nil, err
			}
			return record.Record{"articles": len(outcomes)}, nil
		})
	})
	made.Flags().IntVar(&parallel, "parallel", 1, "Cases at the same time.")
	made.Flags().StringVar(&host, "sandbox-host", "postgres", "Name of the PostgreSQL server in the network of the sandbox, port 5432.")
	return files.flags(made, "The list in Markdown.")
}
