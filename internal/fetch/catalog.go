package fetch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"broom/internal/catalog"
)

// Catalog downloads the published catalogue into dst and says how many games it holds and whether
// what arrived differs from what was already there.
func Catalog(ctx context.Context, url, dst string, opts Options) (games int, changed bool, err error) {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return 0, false, err
	}
	tmp := dst + ".new"
	defer os.Remove(tmp)

	opts.log("fetching the catalogue from %s", url)
	if err := Download(ctx, url, tmp, "", "catalog.yaml", opts); err != nil {
		return 0, false, err
	}

	f, err := os.Open(tmp)
	if err != nil {
		return 0, false, err
	}
	parsed, err := catalog.ParseAll(f, "(downloaded)")
	f.Close()
	if err != nil {
		return 0, false, fmt.Errorf("the downloaded catalogue is not usable, the old one is kept: %w", err)
	}

	before, _ := fileSHA(dst)
	after, err := fileSHA(tmp)
	if err != nil {
		return 0, false, err
	}
	if before == after {
		return len(parsed), false, nil
	}
	if err := os.Rename(tmp, dst); err != nil {
		return 0, false, err
	}
	return len(parsed), true, nil
}

// fileSHA is how "has anything actually changed" is answered. It is asked of the two files rather
// than of the server, because a catalogue is a few kilobytes: the round trip is the cost, and it
// has been paid by the time this is asked. When the catalogue grows enough for that to stop being
// true, a conditional request belongs here instead.
func fileSHA(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
