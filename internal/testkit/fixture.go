package testkit

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"

	"github.com/freQuensy23-coder/Tank/internal/record"
)

func Fixture(t testing.TB, path string) []byte {
	t.Helper()
	if !filepath.IsAbs(path) {
		path = filepath.Join("testdata", path)
	}
	stored, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	data, err := unpack(path, stored)
	if err != nil {
		t.Fatalf("unpack fixture %s: %v", path, err)
	}
	return data
}

func FixtureJSON(t testing.TB, path string) any {
	t.Helper()
	value, err := record.Decode(Fixture(t, path))
	if err != nil {
		t.Fatalf("decode fixture %s: %v", path, err)
	}
	return value
}

func unpack(path string, stored []byte) ([]byte, error) {
	switch {
	case strings.HasSuffix(path, ".gz"):
		reader, err := gzip.NewReader(bytes.NewReader(stored))
		if err != nil {
			return nil, err
		}
		return io.ReadAll(reader)
	case strings.HasSuffix(path, ".zst"):
		reader, err := zstd.NewReader(bytes.NewReader(stored))
		if err != nil {
			return nil, err
		}
		defer reader.Close()
		return io.ReadAll(reader)
	default:
		return stored, nil
	}
}
