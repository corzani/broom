package fetch

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestCovers(t *testing.T) {
	var pic bytes.Buffer
	if err := png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatal(err)
	}
	status, body := http.StatusOK, pic.Bytes()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repo/catalog/covers/e9feb1324fbf.png" {
			t.Errorf("asked for %s", r.URL.Path)
		}
		w.WriteHeader(status)
		w.Write(body)
	}))
	defer srv.Close()

	file := filepath.Join(t.TempDir(), "catalog.yaml")
	if err := os.WriteFile(file, []byte(one("a game")), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "covers")
	cover := filepath.Join(dir, "e9feb1324fbf.png")

	for _, step := range []struct {
		name   string
		status int
		body   []byte
		n      int
		kept   bool
	}{
		{"arrives", http.StatusOK, pic.Bytes(), 1, true},
		{"rubbish keeps the old one", http.StatusOK, []byte("<html>"), 0, true},
		{"a failing server keeps the old one", http.StatusBadGateway, nil, 0, true},
		{"withdrawn", http.StatusNotFound, nil, 0, false},
	} {
		status, body = step.status, step.body
		n, err := Covers(t.Context(), srv.URL+"/repo/catalog.yaml", file, dir, Options{})
		if err != nil || n != step.n {
			t.Errorf("%s: %d covers, %v; want %d", step.name, n, err, step.n)
		}
		got, err := os.ReadFile(cover)
		if (err == nil) != step.kept || step.kept && !bytes.Equal(got, pic.Bytes()) {
			t.Errorf("%s: kept = %v, want %v", step.name, err == nil, step.kept)
		}
	}
}
