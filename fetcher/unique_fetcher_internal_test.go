package fetcher

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	. "github.com/image-server/image-server/test"
)

// countingStore writes a small file for every download
type countingStore struct {
	downloads int32
}

func (s *countingStore) Download(_ context.Context, key, destination string) error {
	atomic.AddInt32(&s.downloads, 1)
	if err := os.MkdirAll(filepath.Dir(destination), 0700); err != nil {
		return err
	}
	return os.WriteFile(destination, []byte("0123456789abcdef"), 0600)
}

func useStore(t *testing.T, s RemoteStore) {
	t.Helper()
	prev := Store
	Store = s
	t.Cleanup(func() { Store = prev })
}

// Requests for one file that join while the previous download is finishing
// must still get a result. Before the fix, a request that joined after the
// waiters were notified but before the entry was removed waited forever.
func TestUniqueFetchLateJoinerIsNotLost(t *testing.T) {
	useStore(t, &countingStore{})
	dir := t.TempDir()

	const workers = 8
	deadline := time.Now().Add(300 * time.Millisecond)
	var wg sync.WaitGroup
	stuck := make(chan string, workers)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; time.Now().Before(deadline); i++ {
				// A few keys, so requests keep meeting on the same entry,
				// and a fresh destination so every round downloads
				dest := filepath.Join(dir, "f", string(rune('a'+i%3)))
				done := make(chan error, 1)
				go func() {
					_, err := NewRemoteFetcher("", "k"+dest, dest).Fetch()
					done <- err
				}()
				select {
				case err := <-done:
					if err != nil {
						t.Errorf("fetch: %v", err)
						return
					}
				case <-time.After(2 * time.Second):
					stuck <- dest
					return
				}
				os.Remove(dest)
			}
		}()
	}
	wg.Wait()
	close(stuck)
	for dest := range stuck {
		t.Fatalf("fetch of %s never returned", dest)
	}
}

// blockingStore waits for release, or for ctx to be done
type blockingStore struct {
	started chan struct{}
	release chan struct{}
}

func newBlockingStore() *blockingStore {
	return &blockingStore{started: make(chan struct{}, 16), release: make(chan struct{})}
}

func (s *blockingStore) Download(ctx context.Context, key, destination string) error {
	s.started <- struct{}{}
	select {
	case <-s.release:
		return os.WriteFile(destination, []byte("0123456789abcdef"), 0600)
	case <-ctx.Done():
		return ctx.Err()
	}
}

// A request that stops waiting gets its context error at once; the shared
// download goes on and the other requests still get its result.
func TestFetchContextWaiterGivesUp(t *testing.T) {
	store := newBlockingStore()
	useStore(t, store)
	dest := filepath.Join(t.TempDir(), "original")

	first := make(chan error, 1)
	go func() {
		_, err := NewRemoteFetcher("", "k", dest).Fetch()
		first <- err
	}()
	<-store.started

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	downloaded, err := NewRemoteFetcher("", "k", dest).FetchContext(ctx)
	Assert(t, errors.Is(err, context.DeadlineExceeded), "got %v, want DeadlineExceeded", err)
	Equals(t, false, downloaded)

	close(store.release)
	select {
	case err := <-first:
		Ok(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("first request never returned")
	}
	_, err = os.Stat(dest)
	Ok(t, err)
}

// A download that does not finish stops after DownloadTimeout; the next
// request starts a new one
func TestDownloadTimeout(t *testing.T) {
	store := newBlockingStore()
	useStore(t, store)
	prev := DownloadTimeout
	DownloadTimeout = 30 * time.Millisecond
	t.Cleanup(func() { DownloadTimeout = prev })
	dest := filepath.Join(t.TempDir(), "original")

	_, err := NewRemoteFetcher("", "k", dest).Fetch()
	Assert(t, errors.Is(err, context.DeadlineExceeded), "got %v, want DeadlineExceeded", err)

	mu.Lock()
	Equals(t, 0, len(downloads))
	mu.Unlock()

	DownloadTimeout = prev
	close(store.release)
	downloaded, err := NewRemoteFetcher("", "k", dest).Fetch()
	Ok(t, err)
	Equals(t, true, downloaded)
	Equals(t, 2, len(store.started))
}

// Only the request that started the download reports downloaded
func TestFetchDownloadedOnlyForFirstRequest(t *testing.T) {
	store := newBlockingStore()
	useStore(t, store)
	dest := filepath.Join(t.TempDir(), "original")

	results := make(chan bool, 3)
	for i := 0; i < 3; i++ {
		go func() {
			downloaded, err := NewRemoteFetcher("", "k", dest).Fetch()
			if err != nil {
				t.Error(err)
			}
			results <- downloaded
		}()
	}
	<-store.started
	// Wait until the other two joined the download
	for {
		mu.Lock()
		n := downloads["store:k"].waiters
		mu.Unlock()
		if n == 2 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	close(store.release)

	count := 0
	for i := 0; i < 3; i++ {
		if <-results {
			count++
		}
	}
	Equals(t, 1, count)
	Equals(t, 0, len(store.started)) // one download only
}
