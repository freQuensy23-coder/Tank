package sandbox

import (
	"context"
	"errors"
	"io"
	"runtime/debug"
	"strconv"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/client"

	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const (
	defaultTimeout = 2 * time.Minute
	fileTimeout    = 5 * time.Minute
	timedOutCode   = 124
	crashMargin    = 15 * time.Second
	killTime       = 15 * time.Second
	drainTime      = 3 * time.Second
	pidTime        = 5 * time.Second
	inspectPause   = 20 * time.Millisecond

	startScript = `echo $$; exec "$@"`
	killScript  = `kill -TERM "-$0" || exit 0
for i in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20; do
kill -0 "-$0" || exit 0
sleep 0.1
done
kill -KILL "-$0"`
)

var errStopped = errors.New("the sandbox container is not running")

type command struct {
	argv           []string
	env            []string
	input          []byte
	timeout        time.Duration
	stdout, stderr io.Writer
}

type finished struct {
	code     int
	timedOut bool
	started  bool
}

func (s *Sandbox) exec(ctx context.Context, id string, c command) (finished, error) {
	if err := ctx.Err(); err != nil {
		return finished{}, err
	}
	seconds := int64((c.timeout + crashMargin + time.Second - 1) / time.Second)
	argv := append([]string{"/bin/sh", "-c", startScript, "sh", "/usr/bin/timeout", "-s", "KILL", strconv.FormatInt(seconds, 10)}, c.argv...)
	created, err := s.docker.ExecCreate(ctx, id, client.ExecCreateOptions{
		AttachStdin: c.input != nil, AttachStdout: true, AttachStderr: true,
		WorkingDir: WorkDir, Env: c.env, Cmd: argv,
	})
	if err != nil {
		return finished{}, err
	}
	stream, err := s.docker.ExecAttach(ctx, created.ID, client.ExecAttachOptions{})
	if err != nil {
		return finished{}, err
	}
	defer stream.Close()

	limited, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	pid := make(chan string, 1)
	output := &firstLine{found: func(line string) { pid <- line }, next: c.stdout}
	done := make(chan error, 1)
	go func() {
		done <- guarded(func() error {
			_, err := stdcopy.StdCopy(output, c.stderr, stream.Reader)
			return errors.Join(err, output.flush())
		})
	}()
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		if c.input == nil {
			return
		}
		_ = guarded(func() error {
			_, err := stream.Conn.Write(c.input)
			return errors.Join(err, stream.CloseWrite())
		})
	}()

	stopped := false
	select {
	case err = <-done:
	case <-limited.Done():
		stopped = true
		err = s.interrupt(ctx, id, pid, stream.Close, done)
	}
	stream.Close()
	<-sent
	if stopped {
		if ctx.Err() != nil {
			return finished{started: true}, ctx.Err()
		}
		return finished{code: timedOutCode, timedOut: true, started: true}, err
	}
	if err != nil {
		return finished{started: true}, failed(err, "The output of the sandbox command was cut off")
	}
	code, err := s.exitCode(ctx, created.ID)
	if err == nil && output.refused {
		return finished{}, errStopped
	}
	return finished{code: code, started: true}, err
}

func guarded(work func() error) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fault.Wrap(fault.Panic, errors.New(string(debug.Stack())), "The sandbox stream reader panicked")
		}
	}()
	return work()
}

func (s *Sandbox) interrupt(ctx context.Context, id string, pid <-chan string, hangUp func(), done <-chan error) error {
	clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), killTime)
	defer cancel()
	known, stop := context.WithTimeout(clean, pidTime)
	defer stop()
	var problem error
	select {
	case group := <-pid:
		problem = s.signal(clean, id, group)
	case <-known.Done():
		problem = fault.Timeout("The sandbox command did not start in time")
	}
	drain, end := context.WithTimeout(clean, drainTime)
	defer end()
	select {
	case <-done:
	case <-drain.Done():
		hangUp()
		<-done
	}
	return problem
}

func (s *Sandbox) signal(ctx context.Context, id, group string) error {
	created, err := s.docker.ExecCreate(ctx, id, client.ExecCreateOptions{
		AttachStdout: true, AttachStderr: true, Cmd: []string{"/bin/sh", "-c", killScript, group},
	})
	if gone(err) {
		return nil
	}
	if err != nil {
		return failed(err, "The sandbox command cannot be stopped")
	}
	stream, err := s.docker.ExecAttach(ctx, created.ID, client.ExecAttachOptions{})
	if err != nil {
		return failed(err, "The sandbox command cannot be stopped")
	}
	defer stream.Close()
	stop := context.AfterFunc(ctx, stream.Close)
	defer stop()
	_, _ = io.Copy(io.Discard, stream.Reader)
	return ctx.Err()
}

func (s *Sandbox) exitCode(ctx context.Context, execID string) (int, error) {
	for {
		state, err := s.docker.ExecInspect(ctx, execID, client.ExecInspectOptions{})
		if err != nil {
			return 0, failed(err, "The exit code of the sandbox command is unknown")
		}
		if !state.Running {
			return state.ExitCode, nil
		}
		if err := s.clock.Sleep(ctx, inspectPause); err != nil {
			return 0, err
		}
	}
}
