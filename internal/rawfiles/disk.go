package rawfiles

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"github.com/klauspost/compress/zstd"
)

const sizeAlwaysStored = 256

type disk struct {
	sync func(*os.File) error
}

func WriteAtomic(path string, data []byte, perm uint32) error {
	d := disk{sync: (*os.File).Sync}
	temporary, err := d.writeTemporary(path, data, fs.FileMode(perm))
	if err != nil {
		return err
	}
	if err := os.Rename(temporary, path); err != nil {
		return errors.Join(err, os.Remove(temporary))
	}
	return d.syncPath(filepath.Dir(path))
}

func (d disk) publish(path string, payload []byte) error {
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return err
	}
	compressed, err := compress(payload)
	if err != nil {
		return err
	}
	temporary, err := d.writeTemporary(path, compressed, 0o666)
	if err != nil {
		return err
	}
	if err := os.Link(temporary, path); err != nil && !errors.Is(err, fs.ErrExist) {
		return errors.Join(err, os.Remove(temporary))
	}
	return os.Remove(temporary)
}

func (d disk) writeTemporary(path string, data []byte, perm fs.FileMode) (string, error) {
	file, err := createTemporary(path, perm)
	if err != nil {
		return "", err
	}
	_, err = file.Write(data)
	if err == nil {
		err = d.sync(file)
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", errors.Join(err, os.Remove(file.Name()))
	}
	return file.Name(), nil
}

func createTemporary(path string, perm fs.FileMode) (*os.File, error) {
	for attempt := 0; ; attempt++ {
		name := path + "." + strconv.Itoa(os.Getpid()) + "-" + strconv.Itoa(attempt) + ".tmp"
		file, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		if !errors.Is(err, fs.ErrExist) {
			return file, err
		}
	}
}

func (d disk) syncPublished(path, root string) error {
	if err := d.syncPath(path); err != nil {
		return err
	}
	boundary := filepath.Dir(root)
	for directory := filepath.Dir(path); ; directory = filepath.Dir(directory) {
		if err := d.syncPath(directory); err != nil {
			return err
		}
		if directory == boundary {
			return nil
		}
	}
}

func (d disk) syncPath(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	err = d.sync(file)
	return errors.Join(err, file.Close())
}

func compress(data []byte) ([]byte, error) {
	encoder, err := zstd.NewWriter(nil,
		zstd.WithEncoderLevel(zstd.EncoderLevelFromZstd(3)),
		zstd.WithEncoderConcurrency(1),
		zstd.WithZeroFrames(true),
		zstd.WithSingleSegment(len(data) < sizeAlwaysStored),
	)
	if err != nil {
		return nil, err
	}
	compressed := encoder.EncodeAll(data, nil)
	return compressed, encoder.Close()
}

func readCompressed(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return decompress(data)
}

func decompress(data []byte) ([]byte, error) {
	decoder, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(1<<62))
	if err != nil {
		return nil, err
	}
	defer decoder.Close()
	return decoder.DecodeAll(data, nil)
}
