package http_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	httpFetcher "github.com/image-server/image-server/fetcher/http"

	. "github.com/image-server/image-server/test"
)

func TestUniqueFetcher(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		fmt.Fprintln(w, `there is some content`)
	}))
	defer ts.Close()

	f := &httpFetcher.Fetcher{}

	defer os.Remove("valid")
	err := f.Fetch(ts.URL, "valid")

	Ok(t, err)
}

func TestUniqueFetcherOnEmptyFiles(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		fmt.Fprintf(w, ``)
	}))
	defer ts.Close()

	f := &httpFetcher.Fetcher{}

	defer os.Remove("blank.jpg")
	err := f.Fetch(ts.URL, "blank.jpg")

	Equals(t, "File is empty", fmt.Sprintf("%s", err))
}

func TestURLEscaping(t *testing.T) {
	path := "//hell[o]/(x)//two%20words/boo.jpg?something=fo(o)"
	expectedPath := "/hell[o]/(x)//two%20words/boo.jpg?something=fo(o)"

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.RequestURI != expectedPath {
			t.Fail()
		}
		w.Header().Set("Content-Type", "image/jpeg")
		fmt.Fprintln(w, `there is some content`)
	}))
	defer ts.Close()

	f := &httpFetcher.Fetcher{}
	defer os.Remove("valid")
	err := f.Fetch(ts.URL+path, "valid")

	Ok(t, err)
}

// A body that stops coming ends with the context, and leaves no file
func TestFetchContextStopsSlowBody(t *testing.T) {
	stop := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		fmt.Fprint(w, "first part of the image")
		w.(http.Flusher).Flush()
		select {
		case <-stop:
		case <-r.Context().Done():
		}
	}))
	defer ts.Close()
	defer close(stop)

	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := (&httpFetcher.Fetcher{}).FetchContext(ctx, ts.URL, filepath.Join(dir, "original"))
	Assert(t, errors.Is(err, context.DeadlineExceeded), "got %v, want DeadlineExceeded", err)
	entries, _ := os.ReadDir(dir)
	Equals(t, 0, len(entries))
}
