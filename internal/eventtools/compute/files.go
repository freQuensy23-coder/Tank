package compute

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/rows"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

const (
	workspace     = "workspace"
	truthFolder   = "market_truth"
	cutoffInNames = "20060102T1504Z"

	folderMode = 0o755
	fileMode   = 0o644
)

func headline() []string {
	return []string{
		"token", "move_class", "class_confidence", "primary_window", "decisive_facts", "divergence", "flags",
	}
}

func fileName(a rows.Analysis, view record.Record) (string, error) {
	at, err := timeprec.ParseTime(view["cutoff"])
	if err != nil {
		return "", err
	}
	name := strings.ReplaceAll(a.TokenID, ":", "_") + "_" + at.UTC().Format(cutoffInNames) + ".json"
	if name != path.Base(name) {
		return "", fault.Value("Token %s cannot name a file", a.TokenID)
	}
	return name, nil
}

func (s *Set) writeFiles(ctx context.Context, sessionID string, analyses []rows.Analysis) ([]any, error) {
	listed := make([]any, 0, len(analyses))
	if len(analyses) == 0 {
		return listed, nil
	}
	root, err := os.OpenRoot(path.Join(s.Folders.Folder(sessionID), workspace))
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	if err := root.Mkdir(truthFolder, folderMode); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	for _, analysis := range analyses {
		view := TruthView(analysis)
		described, err := s.Projection.Describe(ctx, s.Store, view)
		if err != nil {
			return nil, err
		}
		projected, ok := s.Projection.Project(described).(record.Record)
		if !ok {
			return nil, fault.Runtime("Market truth of %s cannot be shown", analysis.TokenID)
		}
		name, err := fileName(analysis, view)
		if err != nil {
			return nil, err
		}
		content, err := record.Dumps(projected, record.Style{SortKeys: true, Indent: 2})
		if err != nil {
			return nil, err
		}
		if err := replace(root, path.Join(truthFolder, name), content, s.IDs.NewID("TMP")); err != nil {
			return nil, err
		}
		entry := record.Record{"path": path.Join("/", workspace, truthFolder, name)}
		for _, key := range headline() {
			if value, given := projected[key]; given {
				entry[key] = value
			}
		}
		listed = append(listed, entry)
	}
	return listed, nil
}

func replace(root *os.Root, target string, content []byte, unique string) (err error) {
	partial := path.Join(path.Dir(target), ".tank-write-"+unique)
	file, err := root.OpenFile(partial, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fileMode)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = root.Remove(partial)
		}
	}()
	if err = file.Chmod(fileMode); err == nil {
		_, err = file.Write(content)
	}
	if err != nil {
		_ = file.Close()
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return root.Rename(partial, target)
}
