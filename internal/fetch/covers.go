package fetch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/png" // the format published covers come in
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"broom/internal/catalog"
)

const (
	maxPublishedCover = 4 << 20
	maxCoverSide      = 4096
)

var errNoCover = errors.New("no cover")

// Covers downloads into dir the picture of every game in the downloaded catalogue at file, so a
// game can be shown before it is installed. They sit beside the catalogue at catalogURL, in
// catalog/covers/<id>.png, and not in the entries: a broom that does not know a field refuses the
// whole catalogue. A picture that cannot be had is never an error.
func Covers(ctx context.Context, catalogURL, file, dir string, opts Options) (int, error) {
	base, err := url.Parse(catalogURL)
	if err != nil {
		return 0, err
	}
	f, err := os.Open(file)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	games, err := catalog.ParseAll(f, "(downloaded)")
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, err
	}

	client := &http.Client{Timeout: 30 * time.Second}
	n := 0
	for _, g := range games {
		dst := filepath.Join(dir, g.ID+".png")
		b, err := getCover(ctx, client, base.JoinPath("..", "catalog", "covers", g.ID+".png").String())
		switch {
		case errors.Is(err, errNoCover):
			os.Remove(dst)
			continue
		case err != nil:
			opts.log("no cover for %s: %v", g.Name, err)
			continue
		}
		if err := os.WriteFile(dst+".new", b, 0o644); err != nil {
			return n, err
		}
		if err := os.Rename(dst+".new", dst); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func getCover(ctx context.Context, client *http.Client, address string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, errNoCover
	}
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New(resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxPublishedCover+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxPublishedCover {
		return nil, errors.New("the picture is too large")
	}
	c, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if c.Width > maxCoverSide || c.Height > maxCoverSide {
		return nil, fmt.Errorf("the picture is too large: %dx%d", c.Width, c.Height)
	}
	return b, nil
}
