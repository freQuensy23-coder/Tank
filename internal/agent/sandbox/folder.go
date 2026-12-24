package sandbox

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const (
	SessionsFolder = "agent-sessions"
	WorkDir        = "/workspace"
	OutputsDir     = "/mnt/session/outputs"
	ImagesDir      = "/mnt/session/images"
	SheetsDir      = "/workspace/token-context"
	UploadsDir     = "/workspace/uploads"
	SkillsDir      = "/home/user/.skills"
	RegistryDir    = SkillsDir + "/tank-data/registry"

	workspacePart = "workspace"
	outputsPart   = "outputs"
	imagesPart    = "images"
	sheetsPart    = "token-context"
	uploadsPart   = "uploads"
	skillsPart    = "skills"
	markerPart    = "container"

	folderMode = 0o700
	fileMode   = 0o644
)

var (
	sessionName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	skillNames  = [...]string{"tank-data", "tank-event-analyst"}
	registries  = [...]string{"registry.yaml", "sources.yaml", "exchange_addresses.yaml"}
)

func Folder(dataDir, sessionID string) string {
	return filepath.Join(dataDir, SessionsFolder, sessionID)
}

type folder struct {
	root          string
	uid, gid      int
	sheets, owned bool
}

func (f folder) path(parts ...string) string {
	return filepath.Join(append([]string{f.root}, parts...)...)
}

func (f folder) parts() []string {
	parts := []string{workspacePart, outputsPart, imagesPart, skillsPart, uploadsPart, filepath.Join(workspacePart, uploadsPart)}
	if f.sheets {
		parts = append(parts, sheetsPart, filepath.Join(workspacePart, sheetsPart))
	}
	return parts
}

func (f folder) prepare() error {
	if err := os.MkdirAll(f.root, folderMode); err != nil {
		return err
	}
	root, err := os.OpenRoot(f.root)
	if err != nil {
		return err
	}
	defer closeQuietly(root)
	for _, part := range f.parts() {
		err := root.Mkdir(part, folderMode)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		if f.owned {
			if err := root.Lchown(part, f.uid, f.gid); err != nil {
				return err
			}
		}
	}
	return nil
}

func closeQuietly(c io.Closer) { _ = c.Close() }

func replaceFile(target string, content []byte, mode fs.FileMode) (err error) {
	parent := filepath.Dir(target)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	file, err := os.CreateTemp(parent, ".tank-write-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(file.Name())
		}
	}()
	_, err = file.Write(content)
	err = errors.Join(err, file.Chmod(mode), file.Sync(), file.Close())
	if err != nil {
		return err
	}
	return os.Rename(file.Name(), target)
}

func syncFile(target string, content []byte) error {
	current, err := os.ReadFile(target)
	if err == nil && bytes.Equal(current, content) {
		return nil
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return replaceFile(target, content, fileMode)
}

func (f folder) writeSheets(sheets map[string]string) error {
	if !f.sheets {
		return nil
	}
	tokens := make([]string, 0, len(sheets))
	for token := range sheets {
		if token == "" || token != filepath.Base(token) {
			return fault.Value("Token %s cannot name a file", token)
		}
		tokens = append(tokens, token)
	}
	slices.Sort(tokens)
	for _, token := range tokens {
		if err := syncFile(f.path(sheetsPart, token+".md"), []byte(sheets[token])); err != nil {
			return err
		}
	}
	return nil
}

func (f folder) writeSkills(gen *config.Generation) error {
	wanted := map[string]bool{}
	write := func(file, target string) error {
		content, err := gen.Bytes(file)
		if err != nil {
			return err
		}
		wanted[target] = true
		return syncFile(target, content)
	}
	for _, name := range skillNames {
		for _, file := range gen.Files("skills/" + name + "/") {
			if err := write(file, f.path(filepath.FromSlash(file))); err != nil {
				return err
			}
		}
	}
	for _, name := range registries {
		if !gen.Has(name) {
			continue
		}
		if err := write(name, f.path(skillsPart, "tank-data", "registry", name)); err != nil {
			return err
		}
	}
	return filepath.WalkDir(f.path(skillsPart), func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || wanted[name] {
			return err
		}
		return os.Remove(name)
	})
}

func (f folder) copyUploads(attachments []contracts.Attachment) (missing int, err error) {
	for _, attachment := range attachments {
		if attachment.Unavailable || !filepath.IsAbs(attachment.Path) || strings.HasPrefix(attachment.Path, UploadsDir+"/") {
			continue
		}
		_, tail, found := cutLast(filepath.ToSlash(filepath.Clean(attachment.Path)), "/"+uploadsPart+"/")
		if !found || !filepath.IsLocal(tail) {
			return missing, fault.Value("The attached file is unavailable")
		}
		target := f.path(uploadsPart, filepath.FromSlash(tail))
		if _, err := os.Lstat(target); err == nil {
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return missing, err
		}
		content, err := os.ReadFile(attachment.Path)
		if errors.Is(err, fs.ErrNotExist) {
			missing++
			continue
		}
		if err != nil {
			return missing, err
		}
		if err := replaceFile(target, content, fileMode); err != nil {
			return missing, err
		}
	}
	return missing, nil
}

func cutLast(s, sep string) (before, after string, found bool) {
	if at := strings.LastIndex(s, sep); at >= 0 {
		return s[:at], s[at+len(sep):], true
	}
	return s, "", false
}

func (f folder) saveImage(content []byte, extension string) (string, error) {
	sum := sha256.Sum256(content)
	name := hex.EncodeToString(sum[:16]) + "." + extension
	if err := syncFile(f.path(imagesPart, name), content); err != nil {
		return "", err
	}
	return ImagesDir + "/" + name, nil
}

func (f folder) hosted(name string) (string, bool) {
	for _, mounted := range [...]struct{ inside, part string }{
		{ImagesDir, imagesPart}, {UploadsDir, uploadsPart}, {SheetsDir, sheetsPart},
	} {
		tail, found := strings.CutPrefix(name, mounted.inside+"/")
		if found && (mounted.part != sheetsPart || f.sheets) {
			return f.path(mounted.part, filepath.FromSlash(tail)), true
		}
	}
	return "", false
}

func (f folder) knownContainer() (string, error) {
	content, err := os.ReadFile(f.path(markerPart))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return string(content), err
}

func (f folder) knowContainer(id string) error {
	return replaceFile(f.path(markerPart), []byte(id), 0o600)
}

func (f folder) remove() error {
	err := os.RemoveAll(f.root)
	if err == nil {
		return nil
	}
	root, opened := os.OpenRoot(filepath.Dir(f.root))
	if opened != nil {
		return errors.Join(err, opened)
	}
	defer closeQuietly(root)
	return errors.Join(unlock(root, filepath.Base(f.root)), os.RemoveAll(f.root))
}

func unlock(parent *os.Root, name string) error {
	if err := parent.Chmod(name, folderMode); err != nil {
		return err
	}
	root, err := parent.OpenRoot(name)
	if err != nil {
		return err
	}
	defer closeQuietly(root)
	listing, err := root.Open(".")
	if err != nil {
		return err
	}
	entries, err := listing.ReadDir(-1)
	closeQuietly(listing)
	for _, entry := range entries {
		if entry.IsDir() {
			err = errors.Join(err, unlock(root, entry.Name()))
		}
	}
	return err
}
