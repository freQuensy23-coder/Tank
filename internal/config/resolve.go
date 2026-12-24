package config

import (
	"io/fs"
	"os"

	"github.com/freQuensy23-coder/Tank/internal/buildinfo"
	"github.com/freQuensy23-coder/Tank/internal/configtree"
	"github.com/freQuensy23-coder/Tank/internal/fault"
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
	return newGeneration(s, captured, configtree.Version(captured, s.BuildSHA), buildinfo.CodeVersion())
}
