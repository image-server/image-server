package fetcher

import (
	"sync"
	"time"

	"github.com/image-server/image-server/info"
)

// DownloadTimeout bounds one download from the remote store or a source URL.
// The download is shared by every request for the same file, so it does not
// stop when one of them gives up.
var DownloadTimeout = 2 * time.Minute

// WaitTimeout bounds how long Fetch waits for a result. It is longer than
// DownloadTimeout, so it only fires when a download does not stop by itself.
var WaitTimeout = DownloadTimeout + 30*time.Second

var mu sync.Mutex // protects downloads
var downloads = map[string]*download{}

// download is one in-flight fetch of a file, shared by every request for it.
// done is closed when err is set.
type download struct {
	done    chan struct{}
	err     error
	waiters int // requests that joined it
}

type FetchResult struct {
	Error        error
	ImageDetails *info.ImageProperties
	Downloaded   bool
}
