package namespaces

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Requests that write into a namespace hold its read lock; renames and
// deletes take the write lock. They wait for in-flight work, so a variant
// being generated cannot recreate the old directory.
//
// A writer that waits does not block new readers: it takes the lock only
// when no reader holds it, and gives up after WriteLockTimeout with
// ErrLockTimeout. A request that never ends therefore costs a rename or
// delete a timeout, never the whole namespace.
var (
	locksMu sync.Mutex
	locks   = map[string]*namespaceLock{}
)

// WriteLockTimeout bounds how long a rename or delete waits for the requests
// and background uploads in a namespace
var WriteLockTimeout = 10 * time.Second

// ErrLockTimeout is returned when a rename or delete cannot get the
// namespace before its deadline: requests in it are still running. Nothing
// was changed; retry later.
var ErrLockTimeout = errors.New("namespace is busy")

type namespaceLock struct {
	refs int // guarded by locksMu

	mu      sync.Mutex
	readers int
	// Background uploads started by requests that held the read lock
	uploads int
	writer  bool
	// changed is closed and replaced whenever the lock may be free
	changed chan struct{}
}

// ReadLock keeps namespace from being renamed or deleted until the returned
// func is called
func ReadLock(namespace string) func() {
	l := acquire(namespace)
	l.mu.Lock()
	for l.writer {
		changed := l.changed
		l.mu.Unlock()
		<-changed
		l.mu.Lock()
	}
	l.readers++
	l.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			l.readers--
			l.notifyLocked()
			l.mu.Unlock()
			release(namespace, l)
		})
	}
}

// TrackUpload registers a background upload into namespace, started while
// holding its read lock. Renames and deletes wait for it, so the upload
// cannot recreate the old namespace afterwards. Call the returned func when
// the upload is done.
func TrackUpload(namespace string) func() {
	l := acquire(namespace)
	l.mu.Lock()
	l.uploads++
	l.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			l.uploads--
			l.notifyLocked()
			l.mu.Unlock()
			release(namespace, l)
		})
	}
}

// writeLock waits until no request or background upload is in any of the
// namespaces, then holds them all until the returned func is called. It
// takes them together and holds none while it waits. It gives up with
// ErrLockTimeout when ctx is done or after WriteLockTimeout, holding nothing.
func writeLock(ctx context.Context, names ...string) (func(), error) {
	ctx, cancel := context.WithTimeout(ctx, WriteLockTimeout)
	defer cancel()

	// Name order, so two writers cannot deadlock on the l.mu of each other
	names = append([]string(nil), names...)
	sort.Strings(names)
	ls := make([]*namespaceLock, len(names))
	for i, n := range names {
		ls[i] = acquire(n)
	}
	releaseAll := func() {
		for i, l := range ls {
			release(names[i], l)
		}
	}

	for {
		for _, l := range ls {
			l.mu.Lock()
		}
		var busy *namespaceLock
		for _, l := range ls {
			if l.writer || l.readers > 0 || l.uploads > 0 {
				busy = l
				break
			}
		}
		// A done context never takes the lock, even a free one
		err := ctx.Err()
		if busy == nil && err == nil {
			for _, l := range ls {
				l.writer = true
				l.mu.Unlock()
			}
			break
		}
		var changed chan struct{}
		if busy != nil {
			changed = busy.changed
		}
		for _, l := range ls {
			l.mu.Unlock()
		}
		if err == nil {
			// Wait for the busy one to change, then look at all again
			select {
			case <-changed:
				continue
			case <-ctx.Done():
				err = ctx.Err()
			}
		}
		releaseAll()
		return nil, fmt.Errorf("%w: %s: %w", ErrLockTimeout, strings.Join(names, ", "), err)
	}

	var once sync.Once
	return func() {
		once.Do(func() {
			for _, l := range ls {
				l.mu.Lock()
				l.writer = false
				l.notifyLocked()
				l.mu.Unlock()
			}
			releaseAll()
		})
	}, nil
}

// notifyLocked wakes everyone waiting for the lock; l.mu must be held
func (l *namespaceLock) notifyLocked() {
	close(l.changed)
	l.changed = make(chan struct{})
}

func acquire(namespace string) *namespaceLock {
	locksMu.Lock()
	defer locksMu.Unlock()
	l, ok := locks[namespace]
	if !ok {
		l = &namespaceLock{changed: make(chan struct{})}
		locks[namespace] = l
	}
	l.refs++
	return l
}

func release(namespace string, l *namespaceLock) {
	locksMu.Lock()
	defer locksMu.Unlock()
	l.refs--
	if l.refs == 0 {
		delete(locks, namespace)
	}
}
