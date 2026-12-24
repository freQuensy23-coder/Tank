package config

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/freQuensy23-coder/Tank/internal/fault"
)

type Source interface {
	Lookup(name string) (value string, ok bool)
}

type variables map[string]string

func (v variables) Lookup(name string) (string, bool) {
	value, ok := v[strings.ToLower(name)]
	return value, ok
}

func environment() map[string]string {
	out := map[string]string{}
	for _, entry := range os.Environ() {
		if name, value, ok := strings.Cut(entry, "="); ok {
			out[name] = value
		}
	}
	return out
}

func Environ() Source {
	out := variables{}
	for _, entry := range os.Environ() {
		if name, value, ok := strings.Cut(entry, "="); ok {
			out[strings.ToLower(name)] = value
		}
	}
	return out
}

func DotEnv(path string) (Source, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) || err == nil && !info.Mode().IsRegular() {
		return variables{}, nil
	}
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(data) {
		return nil, fault.Value("%s is not valid UTF-8", path)
	}
	return parseDotEnv(string(data), environment()), nil
}
