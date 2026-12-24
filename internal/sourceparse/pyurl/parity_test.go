package pyurl

import (
	"path/filepath"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/golden"
)

func splitURL(raw string) (any, error) {
	parts, err := Split(raw)
	if err != nil {
		return nil, err
	}
	var host any
	if name := parts.Hostname(); name != "" {
		host = name
	}
	return []any{
		parts.Scheme, parts.Netloc, parts.Path, parts.Query, parts.Fragment, host, parts.String(),
	}, nil
}

func texts(fn func(texts []string) (any, error)) func(golden.Case) (any, error) {
	return func(c golden.Case) (any, error) {
		args, err := golden.Args(c)
		if err != nil {
			return nil, err
		}
		given := make([]string, len(args))
		for i, arg := range args {
			given[i], _ = arg.(string)
		}
		return fn(given)
	}
}

func TestParity_urllib(t *testing.T) {
	golden.Run(t, filepath.Join("testdata", "golden", "urls.jsonl.gz"),
		map[string]func(golden.Case) (any, error){
			"split_url": texts(func(given []string) (any, error) { return splitURL(given[0]) }),
			"join_url":  texts(func(given []string) (any, error) { return Join(given[0], given[1]) }),
		}, golden.CompareOptions{})
}
