package config

import (
	"runtime/debug"

	"github.com/freQuensy23-coder/Tank/internal/configtree"
)

var Build string

func CodeVersion() string {
	if Build != "" {
		return "tank-capture/" + Build
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		revision, modified := "", false
		for _, setting := range info.Settings {
			switch setting.Key {
			case "vcs.revision":
				revision = setting.Value
			case "vcs.modified":
				modified = setting.Value == "true"
			}
		}
		if revision != "" {
			if modified {
				revision += "-dirty"
			}
			return "tank-capture/" + revision
		}
	}
	return "tank-capture/dev"
}

func CaptureTree(root string) (map[string][]byte, error) { return configtree.CaptureTree(root) }

func Digest(captured map[string][]byte) string { return configtree.Digest(captured) }

func ConfigVersion(root string) (string, error) { return configtree.ConfigVersion(root, Build) }
