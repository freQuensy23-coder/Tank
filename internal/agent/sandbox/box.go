package sandbox

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const (
	python       = "/usr/local/bin/python3"
	shell        = "/bin/bash"
	failedScript = 3
	noLimit      = -1

	startAttempts = 10
)

//go:embed files.py
var filesScript string

type Box struct {
	sandbox  *Sandbox
	folder   folder
	session  string
	spec     string
	replaced bool

	mu      sync.Mutex
	id      string
	unseen  bool
	browser sync.Mutex
	opened  bool
	address string
}

var _ contracts.Box = (*Box)(nil)

type FileTooLarge struct {
	Path  string
	Limit int64
}

func (e *FileTooLarge) Error() string {
	return fmt.Sprintf("%s is larger than %d bytes", e.Path, e.Limit)
}
func (e *FileTooLarge) ErrorKind() string { return "FileTooLarge" }

func (b *Box) Replaced() bool { return b.replaced }
func (b *Box) Spec() string   { return b.spec }

func (b *Box) container() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.id
}

func (b *Box) run(ctx context.Context, c command) (finished, error) {
	for attempt := 1; ; attempt++ {
		id := b.container()
		result, err := b.sandbox.exec(ctx, id, c)
		if result.started || !gone(err) || attempt == startAttempts {
			return result, named(ctx, err)
		}
		if attempt > 1 {
			if err := b.sandbox.clock.Sleep(ctx, settlePause); err != nil {
				return finished{}, err
			}
		}
		if err := b.reopen(ctx, id); err != nil {
			return finished{}, err
		}
	}
}

func named(ctx context.Context, err error) error {
	var kinded fault.Kinded
	if err == nil || ctx.Err() != nil || errors.As(err, &kinded) {
		return err
	}
	return failed(err, "The sandbox command cannot run")
}

func (b *Box) reopen(ctx context.Context, lost string) error {
	unlock, err := b.sandbox.lock(ctx, b.session)
	if err != nil {
		return err
	}
	defer unlock()
	if b.container() != lost {
		return nil
	}
	if _, err := os.Stat(b.folder.root); err != nil {
		return err
	}
	id, _, err := b.sandbox.ensure(ctx, b.session)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.id != id {
		b.id, b.unseen = id, false
	}
	return nil
}

func (b *Box) noticed() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.unseen {
		return nil
	}
	if err := b.folder.knowContainer(b.id); err != nil {
		return err
	}
	b.unseen = false
	return nil
}

type result struct {
	finished
	stdout, stderr string
	extra          int
}

func (r result) output() string {
	text := r.stdout
	if r.stderr != "" {
		text += "\n" + r.stderr
	}
	return trimEnd(text)
}

func (b *Box) shell(ctx context.Context, script string, env []string, timeout time.Duration) (result, error) {
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	stdout, stderr := &sink{limit: keepOutput}, &sink{limit: keepOutput}
	done, err := b.run(ctx, command{
		argv: []string{shell, "-c", script}, env: env, timeout: timeout, stdout: stdout, stderr: stderr,
	})
	if err != nil {
		return result{}, err
	}
	return result{finished: done, stdout: stdout.text(), stderr: stderr.text(), extra: stdout.extra + stderr.extra}, nil
}

func (b *Box) script(ctx context.Context, script string, timeout time.Duration) (result, error) {
	if err := b.noticed(); err != nil {
		return result{}, err
	}
	return b.shell(ctx, script, b.sandbox.env, timeout)
}

func (b *Box) Exec(ctx context.Context, command string, timeout time.Duration) (contracts.ExecResult, error) {
	r, err := b.script(ctx, command, timeout)
	if err != nil {
		return contracts.ExecResult{}, err
	}
	return contracts.ExecResult{Output: r.output(), ExitCode: r.code, TimedOut: r.timedOut}, nil
}

func absolute(name string) (string, error) {
	if name == "" {
		return "", fault.Value("The file path is empty")
	}
	if !path.IsAbs(name) {
		name = path.Join(WorkDir, name)
	}
	return path.Clean(name), nil
}

func (b *Box) files(ctx context.Context, input []byte, stdout io.Writer, args ...string) error {
	return b.filesReport(ctx, input, stdout, &sink{limit: maxResultUnits}, args...)
}

func (b *Box) look(ctx context.Context, stdout io.Writer, args ...string) (rest int, err error) {
	report := &sink{limit: maxResultUnits}
	if err := b.filesReport(ctx, nil, stdout, report, args...); err != nil {
		return 0, err
	}
	err = json.Unmarshal(report.data, &rest)
	return rest, err
}

func (b *Box) filesReport(ctx context.Context, input []byte, stdout io.Writer, stderr *sink, args ...string) error {
	done, err := b.run(ctx, command{
		argv:  append([]string{python, "-I", "-S", "-c", filesScript}, args...),
		input: input, timeout: fileTimeout, stdout: stdout, stderr: stderr,
	})
	switch {
	case err != nil:
		return err
	case done.timedOut:
		return fault.Timeout("The sandbox file operation took too long")
	case done.code == 0:
		return nil
	}
	var problem struct {
		Kind  string `json:"kind"`
		Errno int    `json:"errno"`
		Text  string `json:"text"`
	}
	if done.code != failedScript || json.Unmarshal(stderr.data, &problem) != nil {
		return fault.Runtime("The sandbox file operation failed with exit code %d", done.code)
	}
	if syscall.Errno(problem.Errno) == syscall.EFBIG {
		return syscall.EFBIG
	}
	var cause error
	if problem.Kind == string(fault.FileNotFoundError) {
		cause = fs.ErrNotExist
	}
	return fault.Wrap(fault.Kind(problem.Kind), cause, "%s", problem.Text)
}

func (b *Box) WriteFile(ctx context.Context, name string, content []byte, readOnly bool) error {
	name, err := absolute(name)
	if err != nil {
		return err
	}
	if target, ok := b.folder.hosted(name); ok {
		return replaceFile(target, content, fileMode)
	}
	access := "rw"
	if readOnly {
		access = "ro"
	}
	if content == nil {
		content = []byte{}
	}
	return b.files(ctx, content, io.Discard, "write", name, strconv.Itoa(len(content)), access)
}

func (b *Box) ReadFile(ctx context.Context, name string, limit int64) ([]byte, error) {
	name, err := absolute(name)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = noLimit
	}
	var content bytes.Buffer
	if target, ok := b.folder.hosted(name); ok {
		return readHosted(target, name, limit)
	}
	err = b.files(ctx, nil, &content, "read", name, strconv.FormatInt(limit, 10))
	if errors.Is(err, syscall.EFBIG) {
		return nil, &FileTooLarge{Path: name, Limit: limit}
	}
	if err != nil {
		return nil, err
	}
	return content.Bytes(), nil
}

func readHosted(target, name string, limit int64) ([]byte, error) {
	info, err := os.Stat(target)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fault.Wrap(fault.FileNotFoundError, err, "[Errno 2] No such file or directory: '%s'", name)
	}
	if err != nil {
		return nil, err
	}
	if limit >= 0 && info.Size() > limit {
		return nil, &FileTooLarge{Path: name, Limit: limit}
	}
	return os.ReadFile(target)
}

func (b *Box) Exists(ctx context.Context, name string) (bool, error) {
	name, err := absolute(name)
	if err != nil {
		return false, err
	}
	if target, ok := b.folder.hosted(name); ok {
		_, err := os.Stat(target)
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return err == nil, err
	}
	var answer bytes.Buffer
	if err := b.files(ctx, nil, &answer, "exists", name); err != nil {
		return false, err
	}
	var found bool
	err = json.Unmarshal(answer.Bytes(), &found)
	return found, err
}

func (b *Box) CloseBrowser(ctx context.Context) error {
	browser := b.closeBrowser(ctx)
	unlock, err := b.sandbox.lock(ctx, b.session)
	if err != nil {
		return errors.Join(browser, err)
	}
	defer unlock()
	return errors.Join(browser, b.noticed(), b.sandbox.stop(ctx, b.container()))
}
