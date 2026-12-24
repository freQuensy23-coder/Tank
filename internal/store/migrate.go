package store

import (
	"context"
	"embed"
	"io/fs"
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/fault"
)

//go:embed migrations/*.sql
var migrations embed.FS

const appliedSQL = `SELECT version FROM tank.schema_migrations ORDER BY version COLLATE "C"`

func Versions() []string { return versions(migrations) }

func MigrationScript(applied []string) (string, error) { return pending(migrations, applied) }

func versions(files fs.FS) []string {
	names, err := fs.Glob(files, "migrations/*.sql")
	if err != nil {
		panic(err)
	}
	for i, name := range names {
		names[i] = strings.TrimSuffix(strings.TrimPrefix(name, "migrations/"), ".sql")
	}
	slices.Sort(names)
	return names
}

func pending(files fs.FS, applied []string) (string, error) {
	known := versions(files)
	for _, version := range applied {
		if !slices.Contains(known, version) {
			return "", fault.Runtime("The database has the migration %s, which this binary does not know", version)
		}
	}
	var script strings.Builder
	for _, version := range known {
		if slices.Contains(applied, version) {
			continue
		}
		text, err := fs.ReadFile(files, "migrations/"+version+".sql")
		if err != nil {
			return "", err
		}
		script.Write(text)
		script.WriteString("\nINSERT INTO tank.schema_migrations (version) VALUES ('" + version + "');\n")
	}
	return script.String(), nil
}

func (s *Store) Applied(ctx context.Context) ([]string, error) {
	exists, _, err := One[bool](ctx, s, "SELECT to_regclass('tank.schema_migrations') IS NOT NULL", nil)
	if err != nil || !exists {
		return nil, err
	}
	return Collect[string](ctx, s, appliedSQL, nil)
}

func (s *Store) CheckVersion(ctx context.Context) error {
	applied, err := s.Applied(ctx)
	if err != nil {
		return err
	}
	if known := Versions(); !slices.Equal(applied, known) {
		return fault.Runtime("The database has the migrations [%s], this binary needs [%s]",
			strings.Join(applied, " "), strings.Join(known, " "))
	}
	return nil
}
