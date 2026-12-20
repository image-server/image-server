package http

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

type Fetcher struct{}

var transport *http.Transport

func init() {
	transport = &http.Transport{
		ResponseHeaderTimeout: 10 * time.Second, // Timeout waiting for header
		TLSHandshakeTimeout:   10 * time.Second,
		Dial: (&net.Dialer{
			Timeout: 10 * time.Second, // Connection timeout
			// KeepAlive: 0, // Disable connection keepalive for fetcher transport
		}).Dial,
	}
}

// Fetch is FetchContext without a deadline of its own; the transport
// timeouts still apply
func (f *Fetcher) Fetch(url string, destination string) error {
	return f.FetchContext(context.Background(), url, destination)
}

// FetchContext downloads url to destination unless it is there already. It
// stops when ctx is done. The file appears complete or not at all.
func (f *Fetcher) FetchContext(ctx context.Context, url string, destination string) error {
	if _, err := os.Stat(destination); !os.IsNotExist(err) {
		log.Printf("Fetcher: image is already present on destination: %s", destination)
		return nil
	}
	start := time.Now()

	client := Client{http.Client{Transport: transport}}
	resp, err := client.GetContext(ctx, url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	defer transport.CloseIdleConnections()

	if resp.StatusCode != 200 {
		return fmt.Errorf("Unable to download image: %s, status code: %d", url, resp.StatusCode)
	}

	log.Printf("Downloaded from %s with code %d", url, resp.StatusCode)

	dir := filepath.Dir(destination)
	os.MkdirAll(dir, 0700)

	out, err := os.CreateTemp(dir, ".download-*")
	if err != nil {
		log.Printf("Unable to create file: %s - %v", destination, err)
		return fmt.Errorf("Unable to create file: %s", destination)
	}
	defer os.Remove(out.Name())

	size, err := io.Copy(out, resp.Body)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("Unable to download image: %s: %w", url, err)
	}
	if size < 10 {
		return errors.New("File is empty")
	}
	if err := os.Rename(out.Name(), destination); err != nil {
		return err
	}

	log.Printf("Took %s to download image: %s", time.Since(start), destination)
	return nil
}
