package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/freQuensy23-coder/Tank/internal/app"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/review"
)

const (
	exitDone   = 0
	exitFailed = 1
	exitUsage  = 2
)

type program struct {
	options app.Options
	stdin   io.Reader
	stdout  io.Writer
	stderr  io.Writer
	loaded  *app.App
}

type usageError struct{ text string }

func (e *usageError) Error() string { return e.text }

var (
	errHelp     = errors.New("the command needs a subcommand")
	errNotReady = errors.New("a check failed")
)

func usage(format string, args ...any) error { return &usageError{text: fmt.Sprintf(format, args...)} }

func Main(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, options app.Options) int {
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	context.AfterFunc(ctx, stop)
	if options.Stderr == nil {
		options.Stderr = stderr
	}
	p := &program{options: options, stdin: stdin, stdout: stdout, stderr: stderr}
	root := p.root()
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	called, err := root.ExecuteContextC(ctx)
	return p.finish(called, err)
}

func (p *program) finish(called *cobra.Command, err error) int {
	var wrong *usageError
	switch {
	case err == nil:
		return exitDone
	case errors.Is(err, errHelp):
		called.SetOut(p.stderr)
		_ = called.Help()
		return exitUsage
	case errors.Is(err, errNotReady):
		return exitFailed
	case errors.As(err, &wrong) || fault.KindOf(err) == string(review.UsageError):
		_, _ = fmt.Fprintf(p.stderr, "Usage: %s\nTry '%s --help' for help.\n\nError: %s\n",
			called.UseLine(), called.CommandPath(), err.Error())
		return exitUsage
	}
	text := failure(err)
	if p.loaded != nil {
		text = p.loaded.Secrets.Text(text)
	}
	_, _ = fmt.Fprintln(p.stderr, "Error: "+text)
	return exitFailed
}

func (p *program) root() *cobra.Command {
	root := parent("tank", "Tank operator controls.",
		p.serve(), p.db(), p.cutover(), p.sessions(), p.healthcheck(), p.doctor(), p.review(), p.sources(), p.coverage(),
		p.reanalyse(), p.reaction(), p.tokenContext(), p.replay(), p.calibrate())
	root.CompletionOptions.DisableDefaultCmd = true
	root.SilenceErrors, root.SilenceUsage = true, true
	root.SetHelpCommand(&cobra.Command{Hidden: true, Use: "no-help"})
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return usage("%s", err.Error()) })
	return root
}

func parent(name, short string, children ...*cobra.Command) *cobra.Command {
	made := &cobra.Command{Use: name, Short: short, Args: cobra.ArbitraryArgs, RunE: func(_ *cobra.Command, args []string) error {
		if len(args) > 0 {
			return usage("No such command '%s'.", args[0])
		}
		return errHelp
	}}
	made.AddCommand(children...)
	return made
}

func command(use, short string, run func(ctx context.Context, args []string) error) *cobra.Command {
	names := strings.Fields(use)[1:]
	most := len(names)
	if most > 0 && strings.HasSuffix(names[most-1], "...") {
		most = -1
	}
	return &cobra.Command{
		Use: use, Short: short, DisableFlagsInUseLine: false,
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) < len(names) {
				return usage("Missing argument '%s'.", names[len(args)])
			}
			if most >= 0 && len(args) > most {
				return usage("Got unexpected extra argument (%s)", strings.Join(args[most:], " "))
			}
			return nil
		},
		RunE: func(c *cobra.Command, args []string) error { return run(c.Context(), args) },
	}
}

func (p *program) load() (*app.App, error) {
	a, err := app.Load(p.options)
	if err != nil {
		return nil, err
	}
	p.loaded = a
	return a, nil
}

func (p *program) opened(ctx context.Context, work func(a *app.App) (any, error)) error {
	return p.connected(ctx, true, work)
}

func (p *program) connected(ctx context.Context, market bool, work func(a *app.App) (any, error)) error {
	a, err := p.load()
	if err != nil {
		return err
	}
	defer a.Close()
	if market {
		if err := a.OpenClickHouse(); err != nil {
			return err
		}
	}
	if err := a.OpenStore(ctx); err != nil {
		return err
	}
	return p.show(work(a))
}
