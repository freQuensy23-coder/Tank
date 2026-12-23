package rawfiles

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/freQuensy23-coder/Tank/internal/fault"
	"github.com/freQuensy23-coder/Tank/internal/golden"
	"github.com/freQuensy23-coder/Tank/internal/record"
	"github.com/freQuensy23-coder/Tank/internal/timeprec"
)

var observed = time.Date(2026, 10, 18, 0, 30, 0, 0, time.FixedZone("", 3*3600))

func TestParity_rawfiles(t *testing.T) {
	golden.Run(t, "testdata/golden/rawfiles.jsonl.gz", map[string]func(golden.Case) (any, error){
		"item_path": func(c golden.Case) (any, error) {
			var args []string
			if err := json.Unmarshal(c.Args, &args); err != nil {
				return nil, err
			}
			at, err := timeprec.ParseTime(args[2])
			if err != nil {
				return nil, err
			}
			return ItemPath(args[0], args[1], at)
		},
		"bundle": func(c golden.Case) (any, error) {
			args, err := record.Decode(c.Args)
			if err != nil {
				return nil, err
			}
			value := args.([]any)[0].(record.Record)
			digest, ref, err := New(t.TempDir()).WriteBundle(value)
			return map[string]any{"digest": digest, "name": filepath.Base(ref), "bundle": value}, err
		},
	}, golden.CompareOptions{})
}

func TestReadsFramesWrittenByPython(t *testing.T) {
	for name, want := range map[string]string{"empty.zst": "", "text.zst": strings.Repeat("<rss>Exact original wire bytes</rss>", 40)} {
		got, err := New("testdata").ReadItem(filepath.Join("python", name))
		if err != nil || string(got) != want {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
}

func TestFramesNameTheirSizeBecausePythonRequiresIt(t *testing.T) {
	for _, size := range []int{0, 1, 255, 256, 257, 70000, 3 << 20} {
		data, err := compress(bytes.Repeat([]byte("a"), size))
		if err != nil {
			t.Fatal(err)
		}
		var header zstd.Header
		if err := header.Decode(data); err != nil || !header.HasFCS || header.FrameContentSize != uint64(size) {
			t.Errorf("%d bytes: %+v %v", size, header, err)
		}
	}
}

func TestPort_test_raw_item_writer_exact_hld_path_utc_bytes_and_immutable_conflict(t *testing.T) {
	root := t.TempDir()
	store := New(root)
	payload := []byte("<rss>Exact original wire bytes</rss>")
	ref, sha, err := store.WriteItem("S01", "ITM_example", observed, payload)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(resolved, "raw/items/S01/2026/10/17/ITM_example.json.zst"); ref != want || sha != record.SHA256Bytes(payload) {
		t.Fatalf("%s %s", ref, sha)
	}
	again, sameSHA, err := store.WriteItem("S01", "ITM_example", observed.UTC(), payload)
	if err != nil || again != ref || sameSHA != sha {
		t.Fatalf("%s %s %v", again, sameSHA, err)
	}
	_, _, err = store.WriteItem("S01", "ITM_example", observed, []byte("different body"))
	if fault.KindOf(err) != "ValueError" || err.Error() != "Conflicting immutable raw-item payload" {
		t.Fatal(err)
	}
	if got, err := store.ReadItem(ref); err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("%q %v", got, err)
	}
	if _, _, err := store.WriteItem("../escape", "ITM_example", observed, payload); err == nil {
		t.Fatal("an unsafe source id was accepted")
	}
	noTemporaryFiles(t, root)
}

func noTemporaryFiles(t *testing.T, root string) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
		if strings.HasSuffix(path, ".tmp") {
			t.Errorf("%s was left behind", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAFailedSyncReportsAnErrorAndTheRetrySucceeds(t *testing.T) {
	injected := errors.New("Injected durable storage failure")
	for _, directories := range []bool{false, true} {
		root := t.TempDir()
		store := New(root)
		store.disk.sync = func(f *os.File) error {
			info, err := f.Stat()
			if err != nil {
				return err
			}
			if info.IsDir() == directories {
				return injected
			}
			return f.Sync()
		}
		if ref, _, err := store.WriteItem("S30", "a", observed, []byte("x")); !errors.Is(err, injected) || ref != "" {
			t.Fatalf("directories %v: %q %v", directories, ref, err)
		}
		noTemporaryFiles(t, root)
		if _, _, err := New(root).WriteItem("S30", "a", observed, []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
}

func TestEveryDirectoryUpToTheParentOfTheDataDirectoryIsSynced(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(root, "new", "data")
	store := New(data)
	synced := map[string]bool{}
	store.disk.sync = func(f *os.File) error {
		synced[f.Name()] = true
		return f.Sync()
	}
	ref, _, err := store.WriteItem("S30", "a", observed, []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	for path := ref; path != root; path = filepath.Dir(path) {
		if !synced[path] {
			t.Errorf("%s was not synced", path)
		}
	}
	if synced[root] {
		t.Error("the sync went above the parent of the data directory")
	}
}

func TestConcurrentWritersPublishOneFile(t *testing.T) {
	root := t.TempDir()
	var all sync.WaitGroup
	for range 16 {
		all.Go(func() {
			if _, _, err := New(root).WriteItem("S30", "a", observed, []byte("same")); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	noTemporaryFiles(t, root)
}

func TestReadItemAcceptsRetainedFormats(t *testing.T) {
	root := t.TempDir()
	var packed bytes.Buffer
	writer := gzip.NewWriter(&packed)
	if _, err := writer.Write([]byte("old")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"a.gz": packed.Bytes(), "b.json": []byte("old")} {
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := New("/elsewhere").ReadItem(path); err != nil || string(got) != "old" {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
	if _, err := New(root).ReadItem("absent"); !errors.Is(err, fs.ErrNotExist) {
		t.Error(err)
	}
}

func TestBundlesAreReadBackAndVerified(t *testing.T) {
	store := New(t.TempDir())
	bundle := record.Record{"rows": []any{record.Record{"b": json.Number("2")}, record.Record{"a": 1.5}}}
	digest, ref, err := store.WriteBundle(bundle)
	if err != nil {
		t.Fatal(err)
	}
	if again, sameRef, err := store.WriteBundle(bundle); err != nil || again != digest || sameRef != ref {
		t.Fatalf("%s %s %v", again, sameRef, err)
	}
	if got, err := store.ReadBundle(ref); err != nil || !record.Equal(got, bundle) {
		t.Fatalf("%v %v", got, err)
	}
	other, err := compress([]byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ref, other, 0o600); err != nil {
		t.Fatal(err)
	}
	const mismatch = "Immutable evidence bundle file hash mismatch"
	if _, _, err := store.WriteBundle(bundle); err == nil || err.Error() != mismatch {
		t.Fatal(err)
	}
	if _, err := store.ReadBundle(ref); err == nil || err.Error() != mismatch {
		t.Fatal(err)
	}
}

func TestWriteAtomicReplacesTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	for _, text := range []string{"one", "two"} {
		if err := WriteAtomic(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(path)
		if err != nil || string(got) != text {
			t.Fatalf("%q %v", got, err)
		}
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", info, err)
	}
	noTemporaryFiles(t, filepath.Dir(path))
}
