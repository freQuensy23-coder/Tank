package sandbox

import (
	"context"
	"path/filepath"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"

	"github.com/freQuensy23-coder/Tank/internal/fault"
)

const (
	specLabel     = "org.tank.sandbox.spec"
	instanceLabel = "org.tank.sandbox.instance"
	sessionLabel  = "org.tank.sandbox.session"

	createAttempts = 5
	settlePause    = 200 * time.Millisecond
	stopSeconds    = 2
)

func (s *Sandbox) containerName(sessionID string) string {
	return s.name + "-" + s.instance[:8] + "-" + sessionID
}

func (s *Sandbox) mounts(sessionID string) []mount.Mount {
	sources := []struct {
		part, target string
		readOnly     bool
	}{
		{workspacePart, WorkDir, false},
		{outputsPart, OutputsDir, false},
		{imagesPart, ImagesDir, true},
		{skillsPart, SkillsDir, true},
		{uploadsPart, UploadsDir, true},
	}
	if s.sheets {
		sources = append(sources, struct {
			part, target string
			readOnly     bool
		}{sheetsPart, SheetsDir, true})
	}
	mounts := make([]mount.Mount, 0, len(sources))
	for _, source := range sources {
		m := mount.Mount{Type: mount.TypeBind, Target: source.target, ReadOnly: source.readOnly}
		if s.settings.Volume == "" {
			m.Source = filepath.Join(Folder(s.data, sessionID), source.part)
		} else {
			m.Type, m.Source = mount.TypeVolume, s.settings.Volume
			m.VolumeOptions = &mount.VolumeOptions{NoCopy: true, Subpath: filepath.ToSlash(filepath.Join(SessionsFolder, sessionID, source.part))}
		}
		mounts = append(mounts, m)
	}
	return mounts
}

type shape struct {
	Config *container.Config
	Host   *container.HostConfig
}

func (s *Sandbox) shape(sessionID, imageID string) (shape, string, error) {
	yes, pids := true, s.limits.Pids
	made := shape{
		Config: &container.Config{
			Image:      imageID,
			Entrypoint: []string{},
			Cmd:        []string{"sleep", "infinity"},
			WorkingDir: WorkDir,
			User:       s.user,
			Env:        []string{"HOME=/home/user"},
		},
		Host: &container.HostConfig{
			NetworkMode: container.NetworkMode(s.settings.Network),
			Mounts:      s.mounts(sessionID),
			Init:        &yes,
			CapDrop:     []string{"ALL"},
			SecurityOpt: []string{"no-new-privileges"},
			ShmSize:     s.limits.SharedMemory,
			Resources: container.Resources{
				Memory:     s.limits.Memory,
				MemorySwap: s.limits.Memory,
				NanoCPUs:   s.limits.NanoCPUs,
				PidsLimit:  &pids,
			},
			LogConfig: container.LogConfig{Type: "none"},
		},
	}
	spec, err := digest(made)
	if err != nil {
		return shape{}, "", err
	}
	made.Config.Labels = map[string]string{specLabel: spec, instanceLabel: s.instance, sessionLabel: sessionID}
	return made, spec, nil
}

func (s *Sandbox) ensure(ctx context.Context, sessionID string) (id, spec string, err error) {
	image, err := s.docker.ImageInspect(ctx, s.settings.Image)
	if err != nil {
		return "", "", failed(err, "The sandbox image is not available")
	}
	wanted, spec, err := s.shape(sessionID, image.ID)
	if err != nil {
		return "", "", err
	}
	name := s.containerName(sessionID)
	for range createAttempts {
		found, err := s.docker.ContainerInspect(ctx, name, client.ContainerInspectOptions{})
		switch {
		case err == nil && s.usable(found.Container, spec):
			if err := s.start(ctx, found.Container.ID); err != nil {
				return "", "", err
			}
			return found.Container.ID, spec, nil
		case err == nil:
			if err := s.removeContainer(ctx, found.Container.ID); err != nil {
				return "", "", err
			}
		case !errdefs.IsNotFound(err):
			return "", "", failed(err, "The sandbox container cannot be inspected")
		}
		created, err := s.docker.ContainerCreate(ctx, client.ContainerCreateOptions{Name: name, Config: wanted.Config, HostConfig: wanted.Host})
		if errdefs.IsConflict(err) {
			if err := s.clock.Sleep(ctx, settlePause); err != nil {
				return "", "", err
			}
			continue
		}
		if err != nil {
			return "", "", failed(err, "The sandbox container cannot be created")
		}
		if err := s.start(ctx, created.ID); err != nil {
			return "", "", err
		}
		return created.ID, spec, nil
	}
	return "", "", fault.Runtime("The sandbox container name is still in use")
}

func (s *Sandbox) usable(found container.InspectResponse, spec string) bool {
	if found.Config == nil || found.State == nil || found.Config.Labels[specLabel] != spec {
		return false
	}
	return found.State.Status != container.StateDead && found.State.Status != container.StateRemoving
}

func (s *Sandbox) start(ctx context.Context, id string) error {
	if _, err := s.docker.ContainerStart(ctx, id, client.ContainerStartOptions{}); err != nil {
		return failed(err, "The sandbox container cannot be started")
	}
	return nil
}

func (s *Sandbox) stop(ctx context.Context, id string) error {
	seconds := stopSeconds
	_, err := s.docker.ContainerStop(ctx, id, client.ContainerStopOptions{Timeout: &seconds})
	if err == nil || errdefs.IsNotFound(err) {
		return nil
	}
	return failed(err, "The sandbox container cannot be stopped")
}

func (s *Sandbox) removeContainer(ctx context.Context, id string) error {
	for {
		_, err := s.docker.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
		if err == nil || errdefs.IsNotFound(err) {
			return nil
		}
		if !errdefs.IsConflict(err) {
			return failed(err, "The sandbox container cannot be removed")
		}
		if err := s.clock.Sleep(ctx, settlePause); err != nil {
			return err
		}
	}
}

func failed(err error, text string) error {
	kind := fault.RuntimeError
	switch {
	case errdefs.IsNotFound(err):
		kind = fault.FileNotFoundError
	case client.IsErrConnectionFailed(err):
		kind = fault.ConnectError
	}
	return fault.Wrap(kind, err, "%s", text)
}
