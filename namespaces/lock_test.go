package namespaces

import (
	"context"
	"errors"
	"testing"
	"time"
)

func shortWriteLockTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	prev := WriteLockTimeout
	WriteLockTimeout = d
	t.Cleanup(func() { WriteLockTimeout = prev })
}

// readLockWithin fails the test when ReadLock does not return in time
func readLockWithin(t *testing.T, namespace string, d time.Duration) func() {
	t.Helper()
	got := make(chan func(), 1)
	go func() { got <- ReadLock(namespace) }()
	select {
	case unlock := <-got:
		return unlock
	case <-time.After(d):
		t.Fatal("read lock blocked")
		return nil
	}
}

func lockCount() int {
	locksMu.Lock()
	defer locksMu.Unlock()
	return len(locks)
}

// A request that never releases the namespace makes the writer time out;
// it does not block new requests, neither while the writer waits nor after
func TestWriteLockTimeoutDoesNotBlockReaders(t *testing.T) {
	shortWriteLockTimeout(t, time.Second)
	stuck := ReadLock("a")

	errc := make(chan error, 1)
	go func() {
		_, err := writeLock(context.Background(), "a")
		errc <- err
	}()

	time.Sleep(50 * time.Millisecond) // the writer is waiting
	// Well inside the writer's timeout
	readLockWithin(t, "a", 100*time.Millisecond)()
	select {
	case err := <-errc:
		t.Fatalf("writer returned before its timeout: %v", err)
	default:
	}

	err := <-errc
	if !errors.Is(err, ErrLockTimeout) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v, want ErrLockTimeout", err)
	}
	readLockWithin(t, "a", time.Second)()

	stuck()
	unlock, err := writeLock(context.Background(), "a")
	if err != nil {
		t.Fatal(err)
	}
	unlock()
	if n := lockCount(); n != 0 {
		t.Fatalf("%d locks left", n)
	}
}

// A done context never takes the lock, also a free one
func TestWriteLockDoneContextOnFreeLock(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := writeLock(ctx, "a"); !errors.Is(err, ErrLockTimeout) {
		t.Fatalf("got %v, want ErrLockTimeout", err)
	}
	if n := lockCount(); n != 0 {
		t.Fatalf("%d locks left", n)
	}
}

// A rename waiting for a busy target holds nothing: the source stays
// usable, and the timeout covers both namespaces together
func TestRenameWaitHoldsNeitherNamespace(t *testing.T) {
	shortWriteLockTimeout(t, time.Second)
	root := t.TempDir()
	image(t, root, "a")
	stuck := ReadLock("b")
	defer stuck()
	// a is busy for most of the timeout too: separate deadlines per
	// namespace would wait about 1.75 s
	time.AfterFunc(750*time.Millisecond, ReadLock("a"))

	errc := make(chan error, 1)
	start := time.Now()
	go func() {
		_, err := Rename(root, "a", "b")
		errc <- err
	}()
	time.Sleep(50 * time.Millisecond)
	readLockWithin(t, "a", 100*time.Millisecond)()

	if err := <-errc; !errors.Is(err, ErrLockTimeout) {
		t.Fatalf("got %v, want ErrLockTimeout", err)
	}
	if d := time.Since(start); d > 1500*time.Millisecond {
		t.Fatalf("rename waited %s, more than one timeout", d)
	}
}

// The caller's context ends the wait too
func TestWriteLockStopsWithContext(t *testing.T) {
	stuck := ReadLock("a")
	defer stuck()

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	_, err := writeLock(ctx, "a")
	if !errors.Is(err, ErrLockTimeout) || !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want ErrLockTimeout from the cancel", err)
	}
}

// A writer holding the lock blocks readers until it is done
func TestReadLockWaitsForWriter(t *testing.T) {
	unlock, err := writeLock(context.Background(), "a")
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan func(), 1)
	go func() { got <- ReadLock("a") }()
	select {
	case <-got:
		t.Fatal("read lock taken while the writer held it")
	case <-time.After(50 * time.Millisecond):
	}
	unlock()
	select {
	case readUnlock := <-got:
		readUnlock()
	case <-time.After(time.Second):
		t.Fatal("read lock not taken after the writer was done")
	}
}

// A background upload that does not end makes the writer time out
func TestWriteLockTimeoutWaitingForUpload(t *testing.T) {
	shortWriteLockTimeout(t, 50*time.Millisecond)
	unlock := ReadLock("a")
	uploadDone := TrackUpload("a")
	unlock()

	if _, err := writeLock(context.Background(), "a"); !errors.Is(err, ErrLockTimeout) {
		t.Fatalf("got %v, want ErrLockTimeout", err)
	}
	uploadDone()
	writeUnlock, err := writeLock(context.Background(), "a")
	if err != nil {
		t.Fatal(err)
	}
	writeUnlock()
}

// Admin operations return ErrLockTimeout, change nothing, and leave both
// namespaces of a rename free
func TestAdminOperationsTimeOut(t *testing.T) {
	shortWriteLockTimeout(t, 50*time.Millisecond)
	root := t.TempDir()
	dir := image(t, root, "a")
	stuck := ReadLock("b")

	if _, err := Rename(root, "a", "b"); !errors.Is(err, ErrLockTimeout) {
		t.Fatalf("rename: got %v, want ErrLockTimeout", err)
	}
	if !exists(dir) {
		t.Fatal("rename moved the namespace")
	}
	readLockWithin(t, "a", time.Second)()

	stuck()
	stuck = ReadLock("a")
	defer stuck()
	if _, err := Delete(root, "a"); !errors.Is(err, ErrLockTimeout) {
		t.Fatalf("delete: got %v, want ErrLockTimeout", err)
	}
	if _, err := DeleteImage(root, "a", hash1); !errors.Is(err, ErrLockTimeout) {
		t.Fatalf("delete image: got %v, want ErrLockTimeout", err)
	}
	if !exists(dir) {
		t.Fatal("delete removed the image")
	}
}
