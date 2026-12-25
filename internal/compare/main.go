package compare

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const (
	exitDifferent = 1
	exitFailed    = 2

	postgresVariable = "TANK_TEST_DATABASE_URL"
	intakeLimit      = 2 * time.Hour

	usage = `Usage:
  tank-compare intake CASE OUTPUT [--config FOLDER] [--verbose]
      reads recorded source bodies with the Go code, filters and routes the news; needs ` + postgresVariable + `
  tank-compare diff [--json FILE] FOLDER...
      compares python.json with go.json in every folder; ends with 1 when a difference is not accepted or an entry has no hit`
)

type misuse struct{}

func (misuse) Error() string { return usage }

type variables map[string]string

func (v variables) Lookup(name string) (string, bool) {
	value, ok := v[name]
	return value, ok
}

func Main(ctx context.Context, args []string, out, problems io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(problems, usage)
		return exitFailed
	}
	var err error
	code := 0
	switch args[0] {
	case "intake":
		err = intakeCommand(ctx, args[1:], problems)
	case "diff":
		code, err = diffCommand(args[1:], out, problems)
	default:
		err = misuse{}
	}
	if err != nil {
		_, _ = fmt.Fprintln(problems, err)
		return exitFailed
	}
	return code
}

func intakeCommand(ctx context.Context, args []string, problems io.Writer) (err error) {
	flags := flag.NewFlagSet("intake", flag.ContinueOnError)
	flags.SetOutput(problems)
	folder := flags.String("config", "config", "folder with the configuration")
	verbose := flags.Bool("verbose", false, "write every log line")
	paths, err := positional(flags, args)
	if err != nil {
		return err
	}
	if len(paths) != 2 {
		return misuse{}
	}
	raw, err := os.ReadFile(paths[0])
	if err != nil {
		return err
	}
	level := slog.LevelWarn
	if *verbose {
		level = slog.LevelInfo
	}
	log := slog.New(slog.NewTextHandler(problems, &slog.HandlerOptions{Level: level}))
	data, err := os.MkdirTemp("", "tank-compare-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(data)) }()
	gen, err := generation(data, *folder, log)
	if err != nil {
		return err
	}
	database, drop, err := Scratch(ctx, os.Getenv(postgresVariable))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, drop()) }()
	document, err := Intake(ctx, raw, Deps{Gen: gen, DatabaseURL: database, Log: log, Deadline: intakeLimit})
	if err != nil {
		return err
	}
	text, err := document.MarshalJSON()
	if err != nil {
		return err
	}
	return os.WriteFile(paths[1], text, 0o600)
}

func generation(data, folder string, log *slog.Logger) (*config.Generation, error) {
	settings, err := config.Load(variables{
		"TANK_DATA_DIR": data, "TANK_CONFIG_DIR": folder, "TANK_DATABASE_URL": "postgresql://127.0.0.1:1/absent",
		"TANK_CODEX_AUTH_PATH": filepath.Join(data, "auth.json"), "TANK_BUILD_SHA": strings.Repeat("0", 40),
	}, variables{}, log)
	if err != nil {
		return nil, err
	}
	return config.Resolve(settings)
}

func positional(flags *flag.FlagSet, args []string) ([]string, error) {
	var paths []string
	for len(args) > 0 {
		if err := flags.Parse(args); err != nil {
			return nil, err
		}
		if args = flags.Args(); len(args) > 0 {
			paths, args = append(paths, args[0]), args[1:]
		}
	}
	return paths, nil
}

func diffCommand(args []string, out, problems io.Writer) (int, error) {
	flags := flag.NewFlagSet("diff", flag.ContinueOnError)
	flags.SetOutput(problems)
	whole := flags.String("json", "", "file for the full report")
	folders, err := positional(flags, args)
	if err != nil {
		return 0, err
	}
	if len(folders) == 0 {
		return 0, misuse{}
	}
	var pairs []Pair
	for _, folder := range folders {
		pair := Pair{Name: filepath.Base(folder)}
		for name, target := range map[string]**Document{"python.json": &pair.Old, "go.json": &pair.Fresh} {
			raw, err := os.ReadFile(filepath.Join(folder, name))
			if err != nil {
				return 0, err
			}
			if *target, err = ParseDocument(raw); err != nil {
				return 0, fault.Value("%s of %s: %s", name, folder, err.Error())
			}
		}
		pairs = append(pairs, pair)
	}
	allow, err := Accepted()
	if err != nil {
		return 0, err
	}
	findings, err := Findings()
	if err != nil {
		return 0, err
	}
	report := Compare(pairs, allow, findings)
	if *whole != "" {
		if err := report.save(*whole); err != nil {
			return 0, err
		}
	}
	if err := report.Write(out); err != nil {
		return 0, err
	}
	if len(report.Unexplained)+len(report.Waiting)+len(report.Unused) > 0 {
		return exitDifferent, nil
	}
	return 0, nil
}
