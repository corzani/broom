package fetch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/cavaliergopher/grab/v3"
)

// attempts is how many times a download is retried before giving up.
const attempts = 3

// userAgent is what broom calls itself when it asks for a file. Without it Go sends
// "Go-http-client/1.1", and a fair number of hosts refuse that outright — ModDB, which is where
// several of the catalogue's entries are downloaded from, answers it with 403 and nothing else.
// Saying who is asking is also simply the polite thing for a program that fetches gigabytes.
//
// It does not pretend to be a browser. Tried against ModDB with more than a minute between
// requests, so as not to confuse a refusal with a rate limit: Go's default was refused twice,
// once before and once after, a browser's own string was refused as well — a bare browser name
// with none of the headers a browser sends looks like something pretending — and this one was
// let through.
const userAgent = "broom"

// backoff is the pause after attempt n (0, 1, 2, ...): it grows, so as not to hammer a server that
// is struggling.
func backoff(n int) time.Duration { return time.Duration(1<<n) * time.Second }

// identity is what the server used to say about the file last time. It is there to notice that the
// file changed while we were stopped: grab does not check that by itself, and resuming onto a
// different file would produce a corrupt result we would only discover at the very end, throwing
// away all the work.
type identity struct {
	ETag         string `json:"etag"`
	LastModified string `json:"last_modified"`
}

// Download fetches url into dst going through dst+".part", resuming if that file is already
// there.
//
// The partial file stays where it is when a download fails or is cancelled: that is where the
// next attempt picks up.
func Download(ctx context.Context, url, dst, sha, name string, opts Options) error {
	if name == "" {
		name = filepath.Base(dst)
	}
	part := dst + ".part"
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	// If we are resuming, the remote file has to still be the same one.
	if info, err := os.Stat(part); err == nil && info.Size() > 0 {
		if changed(ctx, url, part, name, opts) {
			opts.log("%s changed on the server: starting over", name)
			os.Remove(part)
			os.Remove(metaFile(part))
		}
	}

	var last error
	for n := range attempts {
		if n > 0 {
			opts.log("trying again in %s (%v)", backoff(n-1), last)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(backoff(n - 1)):
			}
		}
		err := tryDownload(ctx, url, part, sha, name, opts)
		if err == nil {
			if err := os.Rename(part, dst); err != nil {
				return err
			}
			// The note was about the partial file, and there is no partial file any more. Left
			// behind it is eighty bytes of litter per download, for ever.
			os.Remove(metaFile(part))
			return nil
		}
		last = err
		// Wrong content does not get better by retrying, and a cancelled ctx is the user's choice.
		if errors.Is(last, grab.ErrBadChecksum) || ctx.Err() != nil {
			return last
		}
	}
	return fmt.Errorf("%s: %w", url, last)
}

// tryDownload makes one attempt, following the progress.
func tryDownload(ctx context.Context, url, part, sha, name string, opts Options) error {
	req, err := grab.NewRequest(part, url)
	if err != nil {
		return err
	}
	req = req.WithContext(ctx)
	req.HTTPRequest.Header.Set("User-Agent", userAgent)
	req.Label = name
	if sha != "" {
		sum, err := hex.DecodeString(sha)
		if err != nil {
			return fmt.Errorf("sha256 %q: %w", sha, err)
		}
		// deleteOnError: a partial file that does not add up must not be reused for the next resume.
		req.SetChecksum(sha256.New(), sum, true)
	}

	resp := grab.NewClient().Do(req)

	// Written now, with the headers in hand and the partial file on the disk, not when the download
	// finishes: the note tells a later attempt whether the file on the server is still the one we
	// hold a piece of, and the only way to hold a piece is to have been interrupted. Saved at the
	// end it described something already complete and was never there when it was needed.
	// download finishes.
	saveIdentity(part, resp)

	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for done := false; !done; {
		select {
		case <-tick.C:
		case <-resp.Done:
			done = true
		}
		opts.progress(name, resp.BytesComplete(), resp.Size())
	}
	if err := resp.Err(); err != nil {
		return err
	}
	if resp.DidResume {
		opts.log("resumed from %s", humanSize(resp.Size()-resp.BytesComplete()))
	}
	return nil
}

// changed says whether the file on the server is no longer the one we hold a piece of. When in
// doubt it answers no: the final sha256 check is there anyway.
func changed(ctx context.Context, url, part, name string, opts Options) bool {
	old, err := readIdentity(part)
	if err != nil || (old.ETag == "" && old.LastModified == "") {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		opts.log("cannot check whether %s changed: %v", name, err)
		return false
	}
	defer resp.Body.Close()

	fresh := identity{ETag: resp.Header.Get("ETag"), LastModified: resp.Header.Get("Last-Modified")}
	if fresh.ETag == "" && fresh.LastModified == "" {
		return false
	}
	return fresh != old
}

func metaFile(part string) string { return part + ".meta" }

func saveIdentity(part string, resp *grab.Response) {
	if resp.HTTPResponse == nil {
		return
	}
	b, err := json.Marshal(identity{
		ETag:         resp.HTTPResponse.Header.Get("ETag"),
		LastModified: resp.HTTPResponse.Header.Get("Last-Modified"),
	})
	if err == nil {
		os.WriteFile(metaFile(part), b, 0o644)
	}
}

func readIdentity(part string) (identity, error) {
	b, err := os.ReadFile(metaFile(part))
	if err != nil {
		return identity{}, err
	}
	var id identity
	return id, json.Unmarshal(b, &id)
}

// humanSize is only there for the messages.
func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for x := n / unit; x >= unit; x /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGT"[exp])
}
