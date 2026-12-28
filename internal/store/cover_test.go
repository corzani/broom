package store

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"broom/internal/catalog"
)

func picture(t *testing.T, p string, side int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, image.NewRGBA(image.Rect(0, 0, side, side))); err != nil {
		t.Fatal(err)
	}
}

func TestCoverBeforeInstalling(t *testing.T) {
	for _, v := range []string{"XDG_CACHE_HOME", "HOME", "LocalAppData"} {
		t.Setenv(v, t.TempDir())
	}
	l := Layout{Root: t.TempDir()}

	for _, g := range catalog.Builtin() {
		if _, _, err := l.Cover(g); err != nil {
			t.Errorf("%s has no cover on a new machine: %v", g.Name, err)
		}
	}

	dir := t.TempDir()
	g := catalog.Game{ID: "e9feb1324fbf", Source: filepath.Join(dir, "game.yaml")}
	if _, _, err := l.Cover(g); err == nil {
		t.Error("a cover came out of nowhere")
	}
	covers, err := CachedCovers()
	if err != nil {
		t.Fatal(err)
	}
	picture(t, filepath.Join(covers, g.ID+".png"), 2)
	if img, _, err := l.Cover(g); err != nil || img.Bounds().Dx() != 2 {
		t.Errorf("the downloaded cover is not used: %v", err)
	}
	picture(t, filepath.Join(dir, "covers", g.ID+".png"), 3)
	if img, _, err := l.Cover(g); err != nil || img.Bounds().Dx() != 3 {
		t.Errorf("the user's cover does not come first: %v", err)
	}
}
