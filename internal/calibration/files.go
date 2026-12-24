package calibration

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

type cache struct{ dir string }

func (c cache) get(key string) (score float64, found bool, err error) {
	raw, err := os.ReadFile(filepath.Join(c.dir, key+".json"))
	if errors.Is(err, fs.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	stored, err := record.DecodeRecord(raw)
	if err != nil {
		return 0, false, err
	}
	score, numeric := record.Float(stored, "score")
	if !numeric {
		return 0, false, fault.Value("The stored answer %s has no score", key)
	}
	return score, true, nil
}

func (c cache) put(key string, answer record.Object) (float64, error) {
	path := filepath.Join(c.dir, key+".json")
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		text, err := record.Dumps(answer, record.Style{SortKeys: true})
		if err != nil {
			return 0, err
		}
		if err := replace(path, text); err != nil {
			return 0, err
		}
	}
	score, _, err := c.get(key)
	return score, err
}

func replace(path string, data []byte) (err error) {
	temporary, err := os.CreateTemp(filepath.Dir(path), "*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(temporary.Name()))
		}
	}()
	_, err = temporary.Write(data)
	if err = errors.Join(err, temporary.Chmod(0o644), temporary.Close()); err != nil {
		return err
	}
	return os.Rename(temporary.Name(), path)
}

func sortedKeys[T any](values map[string]T) []string { return slices.Sorted(maps.Keys(values)) }

func writeFiles(dir string, p *packet, result record.Object) error {
	scored := make([]any, len(p.items))
	for i, row := range p.items {
		scored[i] = row.scored()
	}
	for _, file := range []struct {
		name   string
		value  any
		indent int
	}{{"scored-items.json", scored, 1}, {"calibration-report.json", result, 2}} {
		text, err := record.Dumps(file.value, record.Style{Indent: file.indent, ASCII: true})
		if err != nil {
			return err
		}
		if err := replace(filepath.Join(dir, file.name), append(text, '\n')); err != nil {
			return err
		}
	}
	return replace(filepath.Join(dir, "thresholds.proposed.yaml"), []byte(proposal(result)))
}

func proposal(result record.Object) string {
	fields := result.Record()
	status := record.Str(fields, "status")
	text := "status: " + status + "\npacket_sha256: " + record.Str(record.Map(fields, "generation"), "packet_sha256") + "\n"
	if status != "PASS" {
		return text
	}
	selected := record.Map(fields, "selected")
	for _, name := range []string{"filter_cutoff", "routing_cutoff"} {
		cutoff, _ := record.Float(selected, name)
		text += name + ": " + yamlFloat(cutoff) + "\n"
	}
	return text
}

func yamlFloat(value float64) string {
	text := record.FloatRepr(value)
	if !strings.Contains(text, ".") {
		text = strings.Replace(text, "e", ".0e", 1)
	}
	return text
}
