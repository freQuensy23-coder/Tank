package buildinfo

import "runtime/debug"

var Commit string

func CodeVersion() string {
	info, _ := debug.ReadBuildInfo()
	return codeVersion(Commit, info)
}

func codeVersion(commit string, info *debug.BuildInfo) string {
	if commit != "" {
		return "tank/" + commit
	}
	if info != nil {
		revision, modified := "", false
		for _, setting := range info.Settings {
			switch setting.Key {
			case "vcs.revision":
				revision = setting.Value
			case "vcs.modified":
				modified = setting.Value == "true"
			}
		}
		if revision != "" && modified {
			revision += "-dirty"
		}
		if revision != "" {
			return "tank/" + revision
		}
	}
	return "tank/dev"
}
