package htmldoc

import (
	"path/filepath"
	"testing"

	"github.com/freQuensy23-coder/Tank/internal/golden"
)

func TestParity_text(t *testing.T) {
	golden.Run(t, filepath.Join("testdata", "golden", "text.jsonl.gz"),
		map[string]func(golden.Case) (any, error){
			"clean": func(c golden.Case) (any, error) {
				args, err := golden.Args(c)
				if err != nil {
					return nil, err
				}
				return Text(args[0].(string)), nil
			},
		}, golden.CompareOptions{})
}
