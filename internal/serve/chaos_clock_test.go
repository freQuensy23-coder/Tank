//go:build docker && chaos

package serve_test

import (
	"context"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/freQuensy23-coder/Tank/internal/clock"
)

const (
	clockVersion = iota
	clockReal
	clockMono
	clockBase
	clockSpeed

	clockPage    = 4096
	longestNap   = 25 * time.Millisecond
	shortestNap  = 10 * time.Millisecond
	clockVarName = "TANK_E2E_CLOCK"
)

var wall clock.System

type sharedClock struct {
	clock.System
	mu    sync.Mutex
	words *[clockPage / 8]int64
}

func openClock(path string) (*sharedClock, error) {
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	if err := file.Truncate(clockPage); err != nil {
		return nil, err
	}
	memory, err := syscall.Mmap(int(file.Fd()), 0, clockPage, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		return nil, err
	}
	return &sharedClock{words: (*[clockPage / 8]int64)(unsafe.Pointer(&memory[0]))}, nil
}

func newClock(t *testing.T, path string, at time.Time, speed int64) *sharedClock {
	t.Helper()
	c, err := openClock(path)
	must(t, err)
	c.store(c.real(), 0, at.UnixNano(), speed)
	return c
}

func (c *sharedClock) real() int64 { return c.System.Now().UnixNano() }

func (c *sharedClock) load() (real, mono, base, speed int64) {
	for {
		version := atomic.LoadInt64(&c.words[clockVersion])
		real, mono = atomic.LoadInt64(&c.words[clockReal]), atomic.LoadInt64(&c.words[clockMono])
		base, speed = atomic.LoadInt64(&c.words[clockBase]), atomic.LoadInt64(&c.words[clockSpeed])
		if version%2 == 0 && version == atomic.LoadInt64(&c.words[clockVersion]) {
			return real, mono, base, speed
		}
	}
}

func (c *sharedClock) store(real, mono, base, speed int64) {
	atomic.AddInt64(&c.words[clockVersion], 1)
	atomic.StoreInt64(&c.words[clockReal], real)
	atomic.StoreInt64(&c.words[clockMono], mono)
	atomic.StoreInt64(&c.words[clockBase], base)
	atomic.StoreInt64(&c.words[clockSpeed], speed)
	atomic.AddInt64(&c.words[clockVersion], 1)
}

func (c *sharedClock) change(speed int64, jump time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	real, mono, base, before := c.load()
	now := c.real()
	if speed == 0 {
		speed = before
	}
	c.store(now, mono+(now-real)*before, base+int64(jump), speed)
}

func (c *sharedClock) Mono() time.Duration {
	real, mono, _, speed := c.load()
	return time.Duration(mono + (c.real()-real)*speed)
}

func (c *sharedClock) Now() time.Time {
	real, mono, base, speed := c.load()
	return time.Unix(0, base+mono+(c.real()-real)*speed).UTC().Truncate(time.Microsecond)
}

func (c *sharedClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil || d <= 0 {
		return err
	}
	for until, nap := c.Mono()+d, shortestNap; nap > 0; {
		if err := c.System.Sleep(ctx, nap); err != nil {
			return err
		}
		_, _, _, speed := c.load()
		nap = min(longestNap, (until-c.Mono()+time.Duration(speed)-1)/time.Duration(speed))
	}
	return nil
}
