package sandbox

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/client"

	"github.com/freQuensy23-coder/Tank/internal/clock"
	"github.com/freQuensy23-coder/Tank/internal/config"
	"github.com/freQuensy23-coder/Tank/internal/contracts"
	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const (
	defaultName = "tank-session"
	imageUser   = 1000
)

type Deps struct {
	Gen            *config.Generation
	Clock          clock.Clock
	Log            *slog.Logger
	Name           string
	DisableBrowser bool
}

type Sandbox struct {
	gen            *config.Generation
	clock          clock.Clock
	log            *slog.Logger
	docker         *client.Client
	settings       config.SandboxSettings
	limits         limits
	env            []string
	data           string
	name           string
	instance       string
	user           string
	uid, gid       int
	owned          bool
	replay         bool
	sheets         bool
	disableBrowser bool

	mu    sync.Mutex
	locks map[string]*sessionLock
	using map[string]*os.File
}

type sessionLock struct {
	held  chan struct{}
	users int
}

var _ contracts.Sandbox = (*Sandbox)(nil)

func New(d Deps) (*Sandbox, error) {
	settings := d.Gen.Settings()
	limited, err := resourceLimits(settings.Sandbox)
	if err != nil {
		return nil, err
	}
	env, err := scriptEnv(settings)
	if err != nil {
		return nil, err
	}
	data, err := filepath.Abs(settings.DataDir)
	if err != nil {
		return nil, err
	}
	docker, err := client.New(client.WithHost(settings.Sandbox.DockerHost))
	if err != nil {
		return nil, fault.Config("TANK_SANDBOX_DOCKER_HOST is not a valid Docker address")
	}
	instance, err := digest([]string{data, settings.Sandbox.Volume})
	if err != nil {
		return nil, err
	}
	s := &Sandbox{
		gen: d.Gen, clock: d.Clock, log: d.Log, docker: docker,
		settings: settings.Sandbox, limits: limited, env: env,
		data: data, name: d.Name, instance: instance,
		uid: os.Getuid(), gid: os.Getgid(),
		replay: settings.Replay, sheets: settings.TokenContextEnabled && !settings.Replay,
		disableBrowser: d.DisableBrowser,
		locks:          map[string]*sessionLock{}, using: map[string]*os.File{},
	}
	if s.name == "" {
		s.name = defaultName
	}
	if s.uid == 0 {
		s.uid, s.gid, s.owned = imageUser, imageUser, true
	}
	s.user = fmt.Sprintf("%d:%d", s.uid, s.gid)
	return s, nil
}

func (s *Sandbox) Ready(ctx context.Context) error {
	if _, err := s.docker.Ping(ctx, client.PingOptions{}); err != nil {
		return failed(err, "Docker does not answer")
	}
	if _, err := s.docker.ImageInspect(ctx, s.settings.Image); err != nil {
		return failed(err, "The sandbox image is not available")
	}
	if _, err := s.docker.NetworkInspect(ctx, s.settings.Network, client.NetworkInspectOptions{}); err != nil {
		return failed(err, "The sandbox network is not available")
	}
	if s.settings.Volume != "" {
		if _, err := s.docker.VolumeInspect(ctx, s.settings.Volume, client.VolumeInspectOptions{}); err != nil {
			return failed(err, "The sandbox volume is not available")
		}
	}
	return nil
}

func (s *Sandbox) folder(sessionID string) folder {
	return folder{root: Folder(s.data, sessionID), uid: s.uid, gid: s.gid, sheets: s.sheets, owned: s.owned}
}

func (s *Sandbox) lock(ctx context.Context, sessionID string) (func(), error) {
	s.mu.Lock()
	held := s.locks[sessionID]
	if held == nil {
		held = &sessionLock{held: make(chan struct{}, 1)}
		s.locks[sessionID] = held
	}
	held.users++
	s.mu.Unlock()
	leave := func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if held.users--; held.users == 0 {
			delete(s.locks, sessionID)
		}
	}
	select {
	case held.held <- struct{}{}:
		return func() { <-held.held; leave() }, nil
	case <-ctx.Done():
		leave()
		return nil, ctx.Err()
	}
}

func (s *Sandbox) use(sessionID string) error {
	folder, err := os.Open(Folder(s.data, sessionID))
	if err != nil {
		return err
	}
	for err = syscall.EINTR; errors.Is(err, syscall.EINTR); {
		err = syscall.Flock(int(folder.Fd()), syscall.LOCK_SH)
	}
	if err != nil {
		closeQuietly(folder)
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if before := s.using[sessionID]; before != nil {
		closeQuietly(before)
	}
	s.using[sessionID] = folder
	return nil
}

func (s *Sandbox) leave(sessionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if folder := s.using[sessionID]; folder != nil {
		closeQuietly(folder)
		delete(s.using, sessionID)
	}
}

func (s *Sandbox) usedElsewhere(sessionID string) bool {
	s.mu.Lock()
	own := s.using[sessionID] != nil
	s.mu.Unlock()
	if own {
		return false
	}
	folder, err := os.Open(Folder(s.data, sessionID))
	if err != nil {
		return false
	}
	defer closeQuietly(folder)
	return errors.Is(syscall.Flock(int(folder.Fd()), syscall.LOCK_EX|syscall.LOCK_NB), syscall.EWOULDBLOCK)
}

func checkSession(sessionID string) error {
	if !sessionName.MatchString(sessionID) {
		return fault.Value("The session id cannot name a sandbox")
	}
	return nil
}

func (s *Sandbox) Open(ctx context.Context, sessionID string, files contracts.SessionFiles) (contracts.Box, error) {
	if err := checkSession(sessionID); err != nil {
		return nil, err
	}
	unlock, err := s.lock(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	defer unlock()
	f := s.folder(sessionID)
	if err := f.prepare(); err != nil {
		return nil, err
	}
	if err := s.use(sessionID); err != nil {
		return nil, err
	}
	if err := f.writeSheets(files.Sheets); err != nil {
		return nil, err
	}
	if err := f.writeSkills(s.gen); err != nil {
		return nil, err
	}
	missing, err := f.copyUploads(files.Attachments)
	if err != nil {
		return nil, err
	}
	if missing > 0 {
		s.log.WarnContext(ctx, "Attached files are gone", "session_id", sessionID, "files", missing)
	}
	id, spec, err := s.ensure(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	known, err := f.knownContainer()
	if err != nil {
		return nil, err
	}
	if known == "" {
		if err := f.knowContainer(id); err != nil {
			return nil, err
		}
		known = id
	}
	return &Box{sandbox: s, folder: f, session: sessionID, id: id, spec: spec, replaced: known != id, unseen: known != id}, nil
}

func (s *Sandbox) Remove(ctx context.Context, sessionID string) error {
	if err := checkSession(sessionID); err != nil {
		return err
	}
	unlock, err := s.lock(ctx, sessionID)
	if err != nil {
		return err
	}
	defer unlock()
	s.leave(sessionID)
	if err := s.removeContainer(ctx, s.containerName(sessionID)); err != nil {
		return err
	}
	return s.folder(sessionID).remove()
}

func (s *Sandbox) sessions(ctx context.Context) ([]string, error) {
	found := map[string]bool{}
	listed, err := s.docker.ContainerList(ctx, client.ContainerListOptions{
		All: true, Filters: client.Filters{}.Add("label", instanceLabel+"="+s.instance),
	})
	if err != nil {
		return nil, failed(err, "The sandbox containers cannot be listed")
	}
	for _, item := range listed.Items {
		found[item.Labels[sessionLabel]] = true
	}
	entries, err := os.ReadDir(filepath.Join(s.data, SessionsFolder))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			found[entry.Name()] = true
		}
	}
	var sessions []string
	for session := range found {
		if checkSession(session) == nil {
			sessions = append(sessions, session)
		}
	}
	slices.Sort(sessions)
	return sessions, nil
}

func (s *Sandbox) Sweep(ctx context.Context, keep func(ctx context.Context, sessionID string) (bool, error)) error {
	sessions, err := s.sessions(ctx)
	if err != nil {
		return err
	}
	var problems []error
	for _, session := range sessions {
		if err := ctx.Err(); err != nil {
			return err
		}
		wanted, err := keep(ctx, session)
		if err == nil && !wanted && !s.usedElsewhere(session) {
			err = s.Remove(ctx, session)
		}
		problems = append(problems, err)
	}
	return errors.Join(problems...)
}

func (s *Sandbox) Close(context.Context) error {
	s.mu.Lock()
	for session, folder := range s.using {
		closeQuietly(folder)
		delete(s.using, session)
	}
	s.mu.Unlock()
	return s.docker.Close()
}

func gone(err error) bool {
	return errors.Is(err, errStopped) || errdefs.IsNotFound(err) || errdefs.IsConflict(err) && strings.Contains(err.Error(), "is not running")
}
