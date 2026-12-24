package replay

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/result"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

type Status string

const (
	Completed Status = "COMPLETED"
	Diverged  Status = "DIVERGED"
	Failed    Status = "FAILED"

	runPrefix = "RPL"

	deadlineExpired = "Replay completion deadline expired"
	cancelled       = "Replay caller cancelled execution"
	inspect         = "Execution failed; inspect the audited session/tool records"
	notAccepted     = "Incomplete or divergent replay output is not a completed acceptance run"
	brokenOutput    = "frozen output integrity failure"
	brokenInput     = "bundle input integrity failure"
)

type Report struct {
	RunID, CaseID       string
	Mode                Mode
	EvidenceMode        string
	Status              Status
	Divergence, Failure record.Record
	Cutoff              string
	Build, MadeFrom     record.Record
	Output              *result.Document
	OutputSHA256        string
	UnavailableEvidence []any
	Turns               int
}

func newReport(c *Case, mode Mode, gen *config.Generation) *Report {
	return &Report{
		RunID: clock.SystemIDs{}.NewID(runPrefix), CaseID: c.id, Mode: mode, EvidenceMode: c.EvidenceMode(),
		Cutoff: timeprec.ISO(c.cutoff), MadeFrom: c.madeFrom, UnavailableEvidence: c.gaps(nil),
		Build: record.Record{"code_version": gen.CodeVersion(), "config_version": gen.ConfigVersion()},
	}
}

func (r *Report) close(caller, limited context.Context, failure error) error {
	divergence, diverged := textOf(failure, kindDivergence)
	switch {
	case failure == nil:
		r.Status = Completed
	case diverged:
		r.Status, r.Divergence = Diverged, record.Record{"reason": divergence}
	default:
		r.Status, r.Output = Failed, nil
		r.Failure = record.Record{"error_type": fault.KindOf(failure), "reason": reasonOf(caller, limited, failure)}
	}
	var err error
	r.OutputSHA256, err = r.outputSHA256()
	return err
}

func reasonOf(caller, limited context.Context, failure error) string {
	if text, ok := textOf(failure, kindReplayError); ok {
		return text
	}
	switch {
	case caller.Err() != nil:
		return cancelled
	case errors.Is(limited.Err(), context.DeadlineExceeded):
		return deadlineExpired
	}
	return inspect
}

func (r *Report) outputSHA256() (string, error) {
	if r.Output == nil {
		return record.SHA256(nil)
	}
	return record.SHA256(r.Output.Record())
}

func (r *Report) Record() record.Record {
	out := record.Record{
		"run_id": r.RunID, "case_id": r.CaseID, "mode": string(r.Mode), "evidence_mode": r.EvidenceMode,
		"status": string(r.Status), "divergence": optional(r.Divergence), "failure": optional(r.Failure),
		"cutoff": r.Cutoff, "build": r.Build, "made_from": optional(r.MadeFrom), "output": nil,
		"output_sha256": r.OutputSHA256, "unavailable_evidence": r.UnavailableEvidence, "turns": r.Turns,
		"performance_evidence": false,
	}
	if r.Output != nil {
		out["output"] = r.Output.Record()
	}
	if r.UnavailableEvidence == nil {
		out["unavailable_evidence"] = []any{}
	}
	return out
}

func optional(row record.Record) any {
	if len(row) == 0 {
		return nil
	}
	return row
}

func (r *Report) MarshalJSON() ([]byte, error) {
	return record.Dumps(r.Record(), record.CanonicalStyle)
}

func Freeze(path string, content []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, os.ErrExist) {
		stored, err := os.ReadFile(path)
		if err == nil && string(stored) != string(content) {
			err = refuse("immutable replay artifact differs: %s", path)
		}
		return err
	}
	if err != nil {
		return err
	}
	_, err = file.Write(content)
	return errors.Join(err, file.Close())
}

func (r *Report) Save(folder string, c *Case) (path string, err error) {
	content, err := r.MarshalJSON()
	if err != nil {
		return "", err
	}
	content = append(content, '\n')
	attempt := filepath.Join(folder, "attempts", r.RunID+".json")
	if err := Freeze(attempt, content); err != nil {
		return "", err
	}
	if r.Status != Completed {
		return attempt, nil
	}
	bundle := filepath.Join(folder, "bundles", c.sha256)
	if err := Freeze(filepath.Join(bundle, "inputs.json"), c.raw); err != nil {
		return attempt, err
	}
	path = filepath.Join(bundle, "outputs.json")
	if _, err := os.Stat(path); err == nil {
		path = filepath.Join(bundle, "reproductions", r.RunID+".json")
	}
	return path, Freeze(path, content)
}

func LoadBundle(folder, sha256 string) (*Case, record.Record, error) {
	if !bundleName.MatchString(sha256) {
		return nil, nil, refuse("invalid bundle digest")
	}
	bundle := filepath.Join(folder, "bundles", sha256)
	raw, err := os.ReadFile(filepath.Join(bundle, "inputs.json"))
	if err != nil {
		return nil, nil, err
	}
	if record.SHA256Bytes(raw) != sha256 {
		return nil, nil, refuse(brokenInput)
	}
	c, err := Load(raw)
	if err != nil {
		return nil, nil, err
	}
	stored, err := os.ReadFile(filepath.Join(bundle, "outputs.json"))
	if err != nil {
		return nil, nil, err
	}
	report, err := record.DecodeRecord(stored)
	if err != nil {
		return nil, nil, err
	}
	_, err = Accepted(report)
	return c, report, err
}

func Accepted(report record.Record) (*result.Document, error) {
	if err := intact(report); err != nil {
		return nil, err
	}
	return result.FromRecord(record.Map(report, "output"))
}

func intact(report record.Record) error {
	if status := report["status"]; status != nil && status != string(Completed) {
		return refuse(notAccepted)
	}
	digest, err := record.SHA256(report["output"])
	if err != nil {
		return err
	}
	if digest != record.Str(report, "output_sha256") {
		return refuse(brokenOutput)
	}
	return nil
}

func Reproduced(report record.Record, again *Report) (same bool, err error) {
	frozen, err := Accepted(report)
	if err != nil || again.Status != Completed {
		return false, err
	}
	if err := sameMode(record.Str(report, "mode"), again.Mode); err != nil {
		return false, err
	}
	if again.Mode == CapturedTools {
		return record.Str(report, "output_sha256") == again.OutputSHA256, nil
	}
	return record.Equal(result.Semantic(frozen).Record(), result.Semantic(again.Output).Record()), nil
}

func sameMode(frozen string, again Mode) error {
	switch {
	case frozen == string(again):
		return nil
	case again == CapturedTools:
		return refuse("Diagnostic reproduction requires a diagnostic bundle")
	}
	return refuse("Full reproduction requires a fresh-session bundle; use explicit diagnostic mode for captured tools")
}
