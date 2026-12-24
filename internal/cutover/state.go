package cutover

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const StateFile = "cutover.json"

type Mark struct {
	Now           time.Time  `json:"now"`
	Jobs          int64      `json:"jobs"`
	JobsCreated   *time.Time `json:"jobs_created"`
	JobsFinished  *time.Time `json:"jobs_finished"`
	ItemsObserved *time.Time `json:"items_observed"`
}

type State struct {
	Mark       *Mark      `json:"mark,omitempty"`
	ReleasedAt *time.Time `json:"released_at,omitempty"`
	BackAt     *time.Time `json:"back_at,omitempty"`
}

func ReadState(dataDir string) (State, error) {
	written, err := os.ReadFile(filepath.Join(dataDir, StateFile))
	if errors.Is(err, fs.ErrNotExist) {
		return State{}, nil
	}
	if err != nil {
		return State{}, err
	}
	var state State
	if err := json.Unmarshal(written, &state); err != nil {
		return State{}, fault.Value("%s is damaged; do not continue before it is repaired by hand", StateFile)
	}
	return state, nil
}

func Release(dataDir string, now time.Time) error {
	state, err := ReadState(dataDir)
	if err != nil || state.ReleasedAt != nil {
		return err
	}
	at := now.UTC()
	state.ReleasedAt = &at
	return writeState(dataDir, state)
}

func writeState(dataDir string, state State) error {
	content, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	file, err := os.CreateTemp(dataDir, StateFile+".*")
	if err != nil {
		return err
	}
	_, err = file.Write(append(content, '\n'))
	err = errors.Join(err, file.Sync(), file.Close())
	if err == nil {
		err = os.Rename(file.Name(), filepath.Join(dataDir, StateFile))
	}
	if err != nil {
		return errors.Join(err, os.Remove(file.Name()))
	}
	return syncDirectory(dataDir)
}

func removeState(dataDir string) error {
	if err := os.Remove(filepath.Join(dataDir, StateFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return syncDirectory(dataDir)
}

func syncDirectory(path string) error {
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(directory.Sync(), directory.Close())
}

func (m Mark) equal(other Mark) bool {
	return m.Jobs == other.Jobs && sameMoment(m.JobsCreated, other.JobsCreated) &&
		sameMoment(m.JobsFinished, other.JobsFinished) && sameMoment(m.ItemsObserved, other.ItemsObserved)
}

func sameMoment(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}
