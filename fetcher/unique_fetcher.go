package fetcher

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"

	httpFetcher "github.com/image-server/image-server/fetcher/http"
)

// ErrNoRemoteStore is returned when a file is not local and no remote base URL is set.
var ErrNoRemoteStore = errors.New("not found locally and no remote store configured")

type UniqueFetcher struct {
	Source      string
	Destination string
	// key is set when the file is read from Store instead of Source
	key string
}

// RemoteStore reads files from remote storage with credentials
type RemoteStore interface {
	// Download stops when ctx is done
	Download(ctx context.Context, key string, destination string) error
}

// Store, when set, is where files missing locally are read from, by key.
// Otherwise they are downloaded over HTTP from the remote base URL.
var Store RemoteStore

func NewUniqueFetcher(source string, destination string) *UniqueFetcher {
	return &UniqueFetcher{Source: source, Destination: destination}
}

// NewRemoteFetcher fetches a stored file: by key from Store when one is set,
// otherwise from url
func NewRemoteFetcher(url string, key string, destination string) *UniqueFetcher {
	if Store != nil {
		// The prefix keeps the dedupe key apart from source URLs
		return &UniqueFetcher{Source: "store:" + key, Destination: destination, key: key}
	}
	return NewUniqueFetcher(url, destination)
}

// Fetch returns a boolean to denote if the image was downloaded.
// This value is false when the image is already present in the filesystem.
// It waits at most WaitTimeout.
func (f *UniqueFetcher) Fetch() (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), WaitTimeout)
	defer cancel()
	return f.FetchContext(ctx)
}

// FetchContext is Fetch, but stops waiting when ctx is done. The download
// itself goes on for the other requests that wait for it; DownloadTimeout
// bounds it.
//
// Even if simultaneous calls request the same image, only the first one
// downloads it; the others wait for its result. Only the request that
// started the download gets downloaded true.
func (f *UniqueFetcher) FetchContext(ctx context.Context) (bool, error) {
	// No remote store: only a local copy can satisfy the request. Checked
	// before the dedupe map, which is keyed by source URL.
	if f.Source == "" {
		if _, err := os.Stat(f.Destination); err != nil {
			return false, ErrNoRemoteStore
		}
		return false, nil
	}

	mu.Lock()
	d, joined := downloads[f.Source]
	if !joined {
		d = &download{done: make(chan struct{})}
		downloads[f.Source] = d
		go f.run(d)
	} else {
		d.waiters++
	}
	mu.Unlock()

	select {
	case <-d.done:
		return !joined && d.err == nil, d.err
	case <-ctx.Done():
		return false, fmt.Errorf("waiting for download of %s: %w", f.Destination, ctx.Err())
	}
}

// run downloads the file, then removes the entry and wakes every waiter in
// one step: a request that finds the entry always sees done closed later,
// and a request after it starts a new download.
func (f *UniqueFetcher) run(d *download) {
	ctx, cancel := context.WithTimeout(context.Background(), DownloadTimeout)
	defer cancel()
	err := f.download(ctx)
	if err == nil {
		log.Printf("Notifying download complete for path %s", f.Destination)
	} else {
		log.Printf("Unable to download image %s", err)
	}

	mu.Lock()
	delete(downloads, f.Source)
	d.err = err
	close(d.done)
	mu.Unlock()
}

// download copies the file to Destination when it is not there yet
func (f *UniqueFetcher) download(ctx context.Context) error {
	_, err := os.Stat(f.Destination)
	if !os.IsNotExist(err) {
		return err
	}
	os.MkdirAll(filepath.Dir(f.Destination), 0700)

	if f.key != "" {
		return Store.Download(ctx, f.key, f.Destination)
	}
	fetcher := &httpFetcher.Fetcher{}
	return fetcher.FetchContext(ctx, f.Source, f.Destination)
}
