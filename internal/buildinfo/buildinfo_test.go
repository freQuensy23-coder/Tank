package buildinfo

import (
	"runtime/debug"
	"testing"
)

func TestCodeVersionNamesTheCommit(t *testing.T) {
	settings := func(pairs ...string) *debug.BuildInfo {
		info := &debug.BuildInfo{}
		for i := 0; i < len(pairs); i += 2 {
			info.Settings = append(info.Settings, debug.BuildSetting{Key: pairs[i], Value: pairs[i+1]})
		}
		return info
	}
	for _, test := range []struct {
		commit string
		info   *debug.BuildInfo
		want   string
	}{
		{"abc", settings("vcs.revision", "other"), "tank/abc"},
		{"", settings("vcs.revision", "abc", "vcs.modified", "false"), "tank/abc"},
		{"", settings("vcs.revision", "abc", "vcs.modified", "true"), "tank/abc-dirty"},
		{"", settings("vcs.modified", "true"), "tank/dev"},
		{"", nil, "tank/dev"},
	} {
		if got := codeVersion(test.commit, test.info); got != test.want {
			t.Errorf("codeVersion(%q) = %q, want %q", test.commit, got, test.want)
		}
	}
}
