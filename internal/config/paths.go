package config

import (
	"os"
	"os/user"
	"path/filepath"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const maxSymlinks = 40

func cleanPath(value string) string {
	root := ""
	if strings.HasPrefix(value, "/") {
		root = "/"
		if strings.HasPrefix(value, "//") && !strings.HasPrefix(value, "///") {
			root = "//"
		}
	}
	var parts []string
	for _, part := range strings.Split(value, "/") {
		if part != "" && part != "." {
			parts = append(parts, part)
		}
	}
	if out := root + strings.Join(parts, "/"); out != "" {
		return out
	}
	return "."
}

func homeDirectory(env Source, name string) (string, error) {
	if name == "" {
		if env != nil {
			if home, ok := env.Lookup("HOME"); ok {
				if home == "" {
					return "/", nil
				}
				return cleanPath(home), nil
			}
		}
		current, err := user.Current()
		if err != nil {
			return "", fault.Runtime("Could not determine home directory.")
		}
		return current.HomeDir, nil
	}
	account, err := user.Lookup(name)
	if err != nil {
		return "", fault.Runtime("Could not determine home directory.")
	}
	return account.HomeDir, nil
}

func defaultCodexAuthPath(env Source) (string, error) {
	root := ""
	if env != nil {
		root, _ = env.Lookup("CODEX_HOME")
	}
	if root == "" {
		root = "~/.codex"
	}
	root = cleanPath(root)
	if name, ok := strings.CutPrefix(root, "~"); ok {
		name, rest, _ := strings.Cut(name, "/")
		home, err := homeDirectory(env, name)
		if err != nil {
			return "", err
		}
		root = strings.TrimSuffix(home, "/") + "/" + rest
	}
	return cleanPath(root + "/auth.json"), nil
}

func resolvePath(path string) (string, error) {
	absolute := path
	if !strings.HasPrefix(path, "/") {
		working, err := os.Getwd()
		if err != nil {
			return "", err
		}
		absolute = working + "/" + path
	}
	pending := strings.Split(absolute, "/")
	current := "/"
	links := 0
	for len(pending) > 0 {
		part := pending[0]
		pending = pending[1:]
		switch part {
		case "", ".":
			continue
		case "..":
			current = filepath.Dir(current)
			continue
		}
		next := filepath.Join(current, part)
		target, err := os.Readlink(next)
		if err != nil {
			current = next
			continue
		}
		if links++; links > maxSymlinks {
			return "", fault.Runtime("Symlink loop from %s", fault.Key(path).Error())
		}
		if strings.HasPrefix(target, "/") {
			current = "/"
		}
		pending = append(strings.Split(target, "/"), pending...)
	}
	return current, nil
}

func within(path, root string) bool {
	return path == root || root == "/" || strings.HasPrefix(path, root+"/")
}
