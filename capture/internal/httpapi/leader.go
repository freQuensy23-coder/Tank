package httpapi

import "sync/atomic"

type Lock interface {
	Held() bool
	Lost() <-chan struct{}
}

type Leader struct{ lock atomic.Pointer[Lock] }

func (l *Leader) Hold(lock Lock) { l.lock.Store(&lock) }

func (l *Leader) Held() bool {
	lock := l.lock.Load()
	return lock != nil && (*lock).Held()
}

func (l *Leader) Lost() bool {
	lock := l.lock.Load()
	if lock == nil {
		return false
	}
	select {
	case <-(*lock).Lost():
		return true
	default:
		return false
	}
}

func (l *Leader) missing() string {
	switch {
	case l.lock.Load() == nil:
		return "standby: waiting for the writer lock"
	case l.Lost():
		return "another writer holds the writer lock"
	case !l.Held():
		return "re-acquiring the writer lock"
	}
	return ""
}
