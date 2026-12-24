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
	"strconv"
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

// Every request broom makes says who is asking. Left to itself Go sends "Go-http-client/1.1",
// which some hosts refuse outright — and a download refused at the first byte looks to the user
// like a catalogue entry that is simply broken.
func TestDownloadSaysWhoIsAsking(t *testing.T) {
	var got struct {
		sync.Mutex
		agents []string
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.Lock()
		got.agents = append(got.agents, r.Header.Get("User-Agent"))
		got.Unlock()
		w.Write([]byte("a small file"))
	}))
	defer srv.Close()

	dst := filepath.Join(t.TempDir(), "thing")
	if err := Download(context.Background(), srv.URL, dst, "", "thing", Options{}); err != nil {
		t.Fatal(err)
	}

	got.Lock()
	defer got.Unlock()
	if len(got.agents) == 0 {
		t.Fatal("the server was never asked for anything")
	}
	for _, a := range got.agents {
		if a != userAgent {
			t.Errorf("asked as %q, want %q", a, userAgent)
		}
	}
}

// A finished download leaves nothing behind but the file. The note beside a partial download says
// what the server was serving, so that a later attempt can tell whether it is still the same
// file; once there is no partial download there is nothing for it to say.
func TestDownloadLeavesNoNoteBehind(t *testing.T) {
	content := []byte(strings.Repeat("whole", 4096))
	srv := httptest.NewServer(&server{content: content, etag: `"v1"`})
	defer srv.Close()

	dst := filepath.Join(t.TempDir(), "file")
	if err := Download(context.Background(), srv.URL, dst, sum(content), "mod.wad", Options{}); err != nil {
		t.Fatal(err)
	}
	for _, leftover := range []string{dst + ".part", dst + ".part.meta"} {
		if _, err := os.Stat(leftover); err == nil {
			t.Errorf("%s was left behind", filepath.Base(leftover))
		}
	}
}

// And an interrupted one leaves it, with what the server said. This is the note the resume needs,
// and it used to be written only when the download succeeded — which is to say, only when it was
// of no use to anybody. Everything here is produced by broom rather than placed by the test: that
// is the whole point, because a test that writes the note itself passes whether or not anything
// ever writes one.
func TestAnInterruptedDownloadLeavesItsNote(t *testing.T) {
	first := []byte(strings.Repeat("first", 8192))
	s := &server{content: first, etag: `"v1"`}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			s.ServeHTTP(w, r)
			return
		}
		s.mu.Lock()
		content, etag := s.content, s.etag
		s.mu.Unlock()
		w.Header().Set("ETag", etag)
		w.Header().Set("Content-Length", strconv.Itoa(len(content)))
		w.WriteHeader(http.StatusOK)
		// Handed over slowly, so that there is something to interrupt.
		for i := 0; i < len(content); i += 512 {
			w.Write(content[i:min(i+512, len(content))])
			w.(http.Flusher).Flush()
			time.Sleep(20 * time.Millisecond)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	dst := filepath.Join(dir, "downloads", "file")

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(150 * time.Millisecond)
		cancel()
	}()
	if err := Download(ctx, srv.URL, dst, sum(first), "mod.wad", Options{}); err == nil {
		t.Fatal("the cancellation should have given an error")
	}

	if _, err := os.Stat(dst + ".part"); err != nil {
		t.Fatalf("the partial file should have stayed: %v", err)
	}
	note, err := readIdentity(dst + ".part")
	if err != nil {
		t.Fatalf("no note was left beside it: %v", err)
	}
	if note.ETag != `"v1"` {
		t.Errorf("the note says %q, the server said %q", note.ETag, `"v1"`)
	}

	// Now the file on the server is a different one. The note is what lets broom see that and
	// start over instead of stitching two halves of two files together.
	second := []byte(strings.Repeat("second", 8192))
	s.change(second, `"v2"`)

	var lines []string
	if err := Download(context.Background(), srv.URL, dst, sum(second), "mod.wad", Options{
		Log: func(r string) { lines = append(lines, r) },
	}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dst); string(b) != string(second) {
		t.Error("it should have started over and taken the new file")
	}
	if !strings.Contains(strings.Join(lines, "\n"), "changed on the server") {
		t.Errorf("it should have said so: %q", lines)
	}
}
