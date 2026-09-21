package fetch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// server serves in-memory content with Range support, and counts the requests it receives.
type server struct {
	mu       sync.Mutex
	content  []byte
	etag     string
	requests []string // "Range: ..." or "" when the request is for the whole thing
	heads    int
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	if r.Method == http.MethodHead {
		s.heads++
	} else {
		s.requests = append(s.requests, r.Header.Get("Range"))
	}
	content, etag := s.content, s.etag
	s.mu.Unlock()

	w.Header().Set("ETag", etag)
	http.ServeContent(w, r, "file.bin", time.Unix(0, 0), strings.NewReader(string(content)))
}

func (s *server) change(fresh []byte, etag string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.content, s.etag = fresh, etag
}

func (s *server) lastRequests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.requests...)
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func TestDownload(t *testing.T) {
	content := []byte(strings.Repeat("doom", 4096))
	s := &server{content: content, etag: `"v1"`}
	srv := httptest.NewServer(s)
	defer srv.Close()

	dst := filepath.Join(t.TempDir(), "downloads", sum(content))
	if err := Download(context.Background(), srv.URL, dst, sum(content), "mod.wad", Options{}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(dst)
	if err != nil || string(b) != string(content) {
		t.Fatalf("content downloaded badly: %v", err)
	}
	if _, err := os.Stat(dst + ".part"); !errors.Is(err, os.ErrNotExist) {
		t.Error("the partial file should have gone")
	}
}

func TestDownloadResumes(t *testing.T) {
	content := []byte(strings.Repeat("ashes", 4096))
	s := &server{content: content, etag: `"v1"`}
	srv := httptest.NewServer(s)
	defer srv.Close()

	dst := filepath.Join(t.TempDir(), "downloads", sum(content))
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	// A previous attempt had already taken the first half.
	half := len(content) / 2
	if err := os.WriteFile(dst+".part", content[:half], 0o644); err != nil {
		t.Fatal(err)
	}

	if err := Download(context.Background(), srv.URL, dst, sum(content), "mod.wad", Options{}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dst); string(b) != string(content) {
		t.Error("the resumed file does not match the original")
	}
	requests := s.lastRequests()
	if len(requests) == 0 || !strings.Contains(requests[len(requests)-1], "bytes=") {
		t.Errorf("it should have asked for a Range, requests = %q", requests)
	}
}

func TestDownloadFileChanged(t *testing.T) {
	first := []byte(strings.Repeat("first", 4096))
	s := &server{content: first, etag: `"v1"`}
	srv := httptest.NewServer(s)
	defer srv.Close()

	dir := t.TempDir()
	dst := filepath.Join(dir, "downloads", "file")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst+".part", first[:100], 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst+".part.meta", []byte(`{"etag":"\"v1\""}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// There is a different file on the server now: resuming would give a badly stitched result.
	second := []byte(strings.Repeat("second", 4096))
	s.change(second, `"v2"`)

	var lines []string
	err := Download(context.Background(), srv.URL, dst, sum(second), "mod.wad", Options{
		Log: func(r string) { lines = append(lines, r) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dst); string(b) != string(second) {
		t.Error("it should have started over and taken the new file")
	}
	if !strings.Contains(strings.Join(lines, "\n"), "changed on the server") {
		t.Errorf("it should have said so: %q", lines)
	}
}

func TestDownloadWrongChecksum(t *testing.T) {
	content := []byte("something")
	srv := httptest.NewServer(&server{content: content, etag: `"v1"`})
	defer srv.Close()

	dst := filepath.Join(t.TempDir(), "file")
	err := Download(context.Background(), srv.URL, dst, sum([]byte("something else")), "mod.wad", Options{})
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("error = %v, expected a checksum problem", err)
	}
	if _, err := os.Stat(dst); !errors.Is(err, os.ErrNotExist) {
		t.Error("a file with a wrong checksum must not stay in the right place")
	}
}

func TestDownloadCancelled(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000000")
		w.WriteHeader(http.StatusOK)
		for range 10 {
			w.Write(make([]byte, 1000))
			w.(http.Flusher).Flush()
			time.Sleep(50 * time.Millisecond)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(120 * time.Millisecond)
		cancel()
	}()

	dst := filepath.Join(t.TempDir(), "file")
	err := Download(ctx, srv.URL, dst, "", "mod.wad", Options{})
	if err == nil {
		t.Fatal("the cancellation should have given an error")
	}
	if _, err := os.Stat(dst + ".part"); err != nil {
		t.Errorf("the partial file should have stayed for the resume: %v", err)
	}
}
