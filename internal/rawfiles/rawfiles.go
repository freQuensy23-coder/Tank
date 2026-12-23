package rawfiles

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/record"
)

const suffix = ".json.zst"

var identifier = regexp.MustCompile(`\A[A-Za-z0-9_-]+\z`)

type Store struct {
	dataDir string
	disk    disk
}

func New(dataDir string) *Store { return &Store{dataDir: dataDir, disk: disk{sync: (*os.File).Sync}} }

func ItemPath(sourceID, itemID string, observedAt time.Time) (string, error) {
	if !identifier.MatchString(sourceID) {
		return "", fault.Value("Invalid raw-item source_id")
	}
	if !identifier.MatchString(itemID) {
		return "", fault.Value("Invalid raw-item item_id")
	}
	return filepath.Join("raw", "items", sourceID, observedAt.UTC().Format("2006/01/02"), itemID+suffix), nil
}

func (s *Store) WriteItem(sourceID, itemID string, observedAt time.Time, payload []byte) (ref, sha string, err error) {
	relative, err := ItemPath(sourceID, itemID, observedAt)
	if err != nil {
		return "", "", err
	}
	root, err := resolve(s.dataDir)
	if err != nil {
		return "", "", err
	}
	path := filepath.Join(root, relative)
	if err := s.disk.publish(path, payload); err != nil {
		return "", "", err
	}
	stored, err := readCompressed(path)
	if err != nil {
		return "", "", err
	}
	if !bytes.Equal(stored, payload) {
		return "", "", fault.Value("Conflicting immutable raw-item payload")
	}
	if err := s.disk.syncPublished(path, root); err != nil {
		return "", "", err
	}
	return path, record.SHA256Bytes(payload), nil
}

func (s *Store) ReadItem(ref string) ([]byte, error) {
	data, err := os.ReadFile(s.locate(ref))
	if err != nil {
		return nil, err
	}
	switch {
	case bytes.HasPrefix(data, []byte{0x28, 0xb5, 0x2f, 0xfd}):
		return decompress(data)
	case bytes.HasPrefix(data, []byte{0x1f, 0x8b}):
		reader, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		return io.ReadAll(reader)
	}
	return data, nil
}

func (s *Store) WriteBundle(bundle record.Record) (digest, ref string, err error) {
	if err := sortRecordLists(bundle); err != nil {
		return "", "", err
	}
	canonical, err := record.Canonical(bundle)
	if err != nil {
		return "", "", err
	}
	root, err := resolve(s.dataDir)
	if err != nil {
		return "", "", err
	}
	encoded := []byte(canonical)
	digest = record.SHA256Bytes(encoded)
	path := filepath.Join(root, "bundles", digest+suffix)
	if err := s.disk.publish(path, encoded); err != nil {
		return "", "", err
	}
	stored, err := readCompressed(path)
	if err != nil {
		return "", "", err
	}
	if record.SHA256Bytes(stored) != digest {
		return "", "", fault.Value("Immutable evidence bundle file hash mismatch")
	}
	if err := s.disk.syncPublished(path, root); err != nil {
		return "", "", err
	}
	return digest, path, nil
}

func (s *Store) ReadBundle(ref string) (record.Record, error) {
	data, err := readCompressed(s.locate(ref))
	if err != nil {
		return nil, err
	}
	if filepath.Base(ref) != record.SHA256Bytes(data)+suffix {
		return nil, fault.Value("Immutable evidence bundle file hash mismatch")
	}
	return record.DecodeRecord(data)
}

func (s *Store) locate(ref string) string {
	if filepath.IsAbs(ref) {
		return ref
	}
	return filepath.Join(s.dataDir, ref)
}

func sortRecordLists(bundle record.Record) error {
	for _, value := range bundle {
		rows, ok := value.([]any)
		if !ok || len(rows) == 0 || !isRecord(rows[0]) {
			continue
		}
		type keyed struct {
			key string
			row any
		}
		sorted := make([]keyed, len(rows))
		for i, row := range rows {
			key, err := record.Canonical(row)
			if err != nil {
				return err
			}
			sorted[i] = keyed{key, row}
		}
		slices.SortStableFunc(sorted, func(a, b keyed) int { return cmp.Compare(a.key, b.key) })
		for i := range sorted {
			rows[i] = sorted[i].row
		}
	}
	return nil
}

func isRecord(v any) bool {
	switch v.(type) {
	case record.Record, record.Object:
		return true
	}
	return false
}

func resolve(dir string) (string, error) {
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if !errors.Is(err, fs.ErrNotExist) {
		return resolved, err
	}
	parent, err := resolve(filepath.Dir(absolute))
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(absolute)), nil
}
