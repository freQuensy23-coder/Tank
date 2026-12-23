package config

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/freQuensy23-coder/Tank/internal/buildinfo"
	"github.com/freQuensy23-coder/Tank/internal/configtree"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

func Resolve(s Settings) (*Generation, error) { return resolve(s, captureTree) }

func resolve(s Settings, capture func(root string) (map[string][]byte, error)) (*Generation, error) {
	root, err := resolvePath(s.ConfigDir)
	if err != nil {
		return nil, err
	}
	for _, sensitive := range []string{s.CodexAuthPath, s.DataDir} {
		resolved, err := resolvePath(sensitive)
		if err != nil {
			return nil, err
		}
		if within(resolved, root) {
			return nil, fault.Value("Credentials and runtime data must be outside the versioned configuration directory")
		}
	}
	directory := cleanPath(s.ConfigDir)
	if info, err := os.Lstat(directory); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		directory = root
	}
	captured, err := capture(directory)
	if err != nil {
		return nil, err
	}
	again, err := capture(directory)
	if err != nil {
		return nil, err
	}
	if !equalTrees(captured, again) {
		return nil, fault.Value("Configuration changed during capture; retry after completing the edit")
	}
	g, err := newGeneration(s, captured, configtree.Version(captured, s.BuildSHA), buildinfo.CodeVersion())
	if err != nil {
		return nil, err
	}
	if err := g.save(); err != nil {
		return nil, err
	}
	return g, nil
}

func (g *Generation) snapshot() ([]byte, error) {
	files := make(record.Record, len(g.captured))
	for name, content := range g.captured {
		files[name] = base64.StdEncoding.EncodeToString(content)
	}
	return record.Dumps(record.Record{
		"config_version": g.configVersion,
		"content_sha256": g.digest,
		"files_base64":   files,
	}, record.SortedStyle)
}

func (g *Generation) save() error {
	payload, err := g.snapshot()
	if err != nil {
		return err
	}
	directory := filepath.Join(g.settings.DataDir, "config_versions")
	if err := os.MkdirAll(directory, 0o777); err != nil {
		return err
	}
	target := filepath.Join(directory, g.configVersion+".json")
	existing, err := os.ReadFile(target)
	if err == nil {
		if !bytes.Equal(existing, payload) {
			return fault.Value("Versioned configuration collision: %s", g.configVersion)
		}
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return replaceFile(directory, target, payload)
}

func replaceFile(directory, target string, payload []byte) (err error) {
	temporary, err := os.CreateTemp(directory, "tmp*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(temporary.Name()))
		}
	}()
	_, err = temporary.Write(payload)
	if err == nil {
		err = temporary.Sync()
	}
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(temporary.Name(), target)
}
