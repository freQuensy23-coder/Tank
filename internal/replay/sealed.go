package replay

import (
	"encoding/json"
	"os"
	"strconv"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

func EvaluateFrozen(outputPath, sealedPath string) (record.Record, error) {
	report, err := readRecord(outputPath)
	if err != nil {
		return nil, err
	}
	if err := intact(report); err != nil {
		return nil, err
	}
	sealed, err := readRecord(sealedPath)
	if err != nil {
		return nil, err
	}
	assertions, ok := sealed["assertions"].([]any)
	if !ok {
		return nil, fault.Key("assertions")
	}
	passed, checks := true, []any{}
	for _, value := range assertions {
		assertion, _ := value.(record.Record)
		path, ok := assertion["path"].([]any)
		if !ok {
			return nil, fault.Key("path")
		}
		wanted, ok := assertion["equals"]
		if !ok {
			return nil, fault.Key("equals")
		}
		found := report["output"]
		for _, component := range path {
			if found, err = inside(found, component); err != nil {
				return nil, err
			}
		}
		right := record.Equal(found, wanted)
		passed = passed && right
		checks = append(checks, record.Record{"path": path, "passed": right})
	}
	return record.Record{"passed": passed, "checks": checks}, nil
}

func readRecord(path string) (record.Record, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return record.DecodeRecord(raw)
}

func inside(value, component any) (any, error) {
	switch x := value.(type) {
	case record.Record:
		name, _ := component.(string)
		if found, ok := x[name]; ok {
			return found, nil
		}
		return nil, fault.Key(name)
	case []any:
		at, ok := position(component)
		if at < 0 {
			at += len(x)
		}
		if ok && at >= 0 && at < len(x) {
			return x[at], nil
		}
		return nil, fault.Value("list index out of range")
	}
	return nil, fault.Type("a sealed path leads into a value without parts")
}

func position(component any) (int, bool) {
	number, ok := component.(json.Number)
	if !ok {
		return 0, false
	}
	at, err := strconv.Atoi(number.String())
	return at, err == nil
}
