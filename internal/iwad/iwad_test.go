package iwad

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"broom/internal/catalog"
	"broom/internal/fetch"
)

// write creates file p with the given content, including the directories it needs.
func write(t *testing.T, p, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFind(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "flat", "DOOM2.WAD"), "x")
	write(t, filepath.Join(dir, "steam", "Doom 2", "base", "doom2.wad"), "x")
	write(t, filepath.Join(dir, "deep", "a", "b", "c", "d", "e", "doom2.wad"), "x")

	if _, err := find(filepath.Join(dir, "flat"), "doom2.wad", 0); err != nil {
		t.Errorf("uppercase name not found: %v", err)
	}
	if _, err := find(filepath.Join(dir, "steam"), "doom2.wad", maxDepth); err != nil {
		t.Errorf("file in a subdirectory not found: %v", err)
	}
	if _, err := find(filepath.Join(dir, "steam"), "doom2.wad", 0); err == nil {
		t.Error("without recursion it should not have found it")
	}
	if _, err := find(filepath.Join(dir, "deep"), "doom2.wad", maxDepth); err == nil {
		t.Error("beyond the maximum depth it should not have found it")
	}
	if _, err := find(filepath.Join(dir, "missing"), "doom2.wad", 0); err == nil {
		t.Error("expected an error for a directory that does not exist")
	}
}

func TestResolve(t *testing.T) {
	dir := t.TempDir()
	shared := filepath.Join(dir, "shared")
	write(t, filepath.Join(shared, "doom2.wad"), "shared one")
	local := filepath.Join(dir, "local")
	write(t, filepath.Join(local, "doom2.wad"), "local one")
	write(t, filepath.Join(local, "freedoom2.wad"), "free one")

	st, err := Resolve("doom2", shared, []string{local})
	if err != nil || !st.Ready() || st.Shared != filepath.Join(shared, "doom2.wad") || st.Source != "" {
		t.Errorf("shared takes precedence: %+v, %v", st, err)
	}

	st, err = Resolve("freedoom2", shared, []string{local})
	if err != nil || st.Ready() || st.Source != filepath.Join(local, "freedoom2.wad") {
		t.Errorf("local copy not found: %+v, %v", st, err)
	}

	st, err = Resolve("plutonia", shared, []string{local})
	if !errors.Is(err, ErrNotFound) || st.File != "plutonia.wad" {
		t.Errorf("expected ErrNotFound: %+v, %v", st, err)
	}

	if _, err := Resolve("quake", shared, nil); err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Errorf("error = %v, expected an unknown iwad", err)
	}
}

func TestImport(t *testing.T) {
	dir := t.TempDir()
	shared := filepath.Join(dir, "shared")
	src := write(t, filepath.Join(dir, "steam", "FREEDOOM2.WAD"), "content")

	st := Status{Key: "freedoom2", File: "freedoom2.wad", Source: src}
	got, err := Import(st, shared)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(shared, "freedoom2.wad")
	if got != want {
		t.Errorf("Import() = %q, want %q", got, want)
	}
	if b, err := os.ReadFile(want); err != nil || string(b) != "content" {
		t.Errorf("content copied badly: %q, %v", b, err)
	}
	entries, err := os.ReadDir(shared)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("something else was left in shared/: %v", entries)
	}

	// An IWAD already in shared/ is not copied again.
	already := Status{Key: "freedoom2", File: "freedoom2.wad", Shared: want}
	if got, err := Import(already, shared); err != nil || got != want {
		t.Errorf("Import() on an already-ready IWAD = %q, %v", got, err)
	}
	if _, err := Import(Status{File: "doom2.wad"}, shared); !errors.Is(err, ErrNotFound) {
		t.Errorf("error = %v, want ErrNotFound", err)
	}
}

// zipWithEntries creates a test archive and returns its path.
func zipWithEntries(t *testing.T, dir string, entries map[string]string) string {
	t.Helper()

	p := filepath.Join(dir, "archive.zip")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	for name, content := range entries {
		e, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestExtractFromZip(t *testing.T) {
	dir := t.TempDir()
	shared := filepath.Join(dir, "shared")
	content := "fake freedoom"
	sum := sha256.Sum256([]byte(content))
	archive := zipWithEntries(t, dir, map[string]string{
		"freedoom-0.13.0/FREEDOOM2.WAD": content,
		"freedoom-0.13.0/README.html":   "not needed",
	})

	s := Source{URL: "https://example/archive.zip", Name: "freedoom2.wad", SHA256: hex.EncodeToString(sum[:])}
	got, err := ExtractFromZip(s, archive, shared)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(shared, "freedoom2.wad"); got != want {
		t.Errorf("path = %q, want %q", got, want)
	}
	if b, err := os.ReadFile(got); err != nil || string(b) != content {
		t.Errorf("content = %q, %v", b, err)
	}
	if entries, _ := os.ReadDir(shared); len(entries) != 1 {
		t.Errorf("leftovers in shared/: %v", entries)
	}

	// Different hash: no file and no leftovers.
	wrong := Source{Name: "freedoom2.wad", SHA256: strings.Repeat("0", 64)}
	otherShared := filepath.Join(dir, "other")
	if _, err := ExtractFromZip(wrong, archive, otherShared); err == nil || !strings.Contains(err.Error(), "sha256") {
		t.Errorf("error = %v, expected an sha256 problem", err)
	}
	if entries, _ := os.ReadDir(otherShared); len(entries) != 0 {
		t.Errorf("after a wrong hash nothing must be left: %v", entries)
	}

	// Missing entry.
	if _, err := ExtractFromZip(Source{Name: "doom2.wad"}, archive, shared); err == nil {
		t.Error("an IWAD not present in the archive should have given an error")
	}
}

func TestFetch(t *testing.T) {
	dir := t.TempDir()
	content := "fake freedoom, but long enough"
	sum := sha256.Sum256([]byte(content))
	archive := zipWithEntries(t, dir, map[string]string{"freedoom-0.13.0/freedoom2.wad": content})
	zipBytes, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}

	var requests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		http.ServeContent(w, r, "freedoom-0.13.0.zip", time.Unix(0, 0), bytes.NewReader(zipBytes))
	}))
	defer srv.Close()

	s := Source{
		URL:    srv.URL + "/freedoom-0.13.0.zip",
		Name:   "freedoom2.wad",
		SHA256: hex.EncodeToString(sum[:]),
	}
	cache := t.TempDir()
	shared := filepath.Join(t.TempDir(), "shared")

	got, err := Fetch(t.Context(), s, shared, cache, fetch.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(got); err != nil || string(b) != content {
		t.Errorf("extracted wad = %q, %v", b, err)
	}
	// With no archive hash the cache keeps it under the file name.
	if _, err := os.Stat(filepath.Join(cache, "freedoom-0.13.0.zip")); err != nil {
		t.Errorf("the archive should have stayed in the cache: %v", err)
	}

	// The second time the archive comes from the cache, without touching the network.
	before := requests
	otherShared := filepath.Join(t.TempDir(), "shared2")
	if _, err := Fetch(t.Context(), s, otherShared, cache, fetch.Options{}); err != nil {
		t.Fatal(err)
	}
	if requests != before {
		t.Errorf("it downloaded again: requests %d -> %d", before, requests)
	}

	// If the extracted content does not add up, the cached archive is thrown away.
	wrong := Source{URL: s.URL, Name: "freedoom2.wad", SHA256: strings.Repeat("0", 64)}
	if _, err := Fetch(t.Context(), wrong, filepath.Join(dir, "third"), cache, fetch.Options{}); err == nil {
		t.Fatal("a wrong hash should have given an error")
	}
	if _, err := os.Stat(filepath.Join(cache, "freedoom-0.13.0.zip")); !errors.Is(err, os.ErrNotExist) {
		t.Error("the suspect archive should have been thrown away")
	}
}

// With the archive hash the download stops straight away if the wrong thing arrives, without
// waiting to have extracted it.
func TestFetchWithVerifiedArchive(t *testing.T) {
	dir := t.TempDir()
	content := "fake freedoom"
	wadSum := sha256.Sum256([]byte(content))
	archive := zipWithEntries(t, dir, map[string]string{"freedoom-0.13.0/freedoom2.wad": content})
	zipBytes, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	zipSum := sha256.Sum256(zipBytes)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "archive.zip", time.Unix(0, 0), bytes.NewReader(zipBytes))
	}))
	defer srv.Close()

	base := Source{
		URL:    srv.URL + "/freedoom-0.13.0.zip",
		Name:   "freedoom2.wad",
		SHA256: hex.EncodeToString(wadSum[:]),
	}
	cache := t.TempDir()

	good := base
	good.ArchiveSHA256 = hex.EncodeToString(zipSum[:])
	if _, err := Fetch(t.Context(), good, filepath.Join(dir, "shared"), cache, fetch.Options{}); err != nil {
		t.Fatal(err)
	}
	// With the hash known the archive sits in the cache under its sha256.
	if _, err := os.Stat(filepath.Join(cache, good.ArchiveSHA256)); err != nil {
		t.Errorf("the archive should have sat in the cache under its hash: %v", err)
	}

	bad := base
	bad.ArchiveSHA256 = strings.Repeat("1", 64)
	_, err = Fetch(t.Context(), bad, filepath.Join(dir, "shared2"), t.TempDir(), fetch.Options{})
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("error = %v, expected a checksum problem on the archive", err)
	}
}

func TestSources(t *testing.T) {
	for key, s := range Sources {
		if !Free[key] {
			t.Errorf("%s: only what is free may be downloaded", key)
		}
		if s.Name != catalog.IWADs[key] {
			t.Errorf("%s: the extracted name (%s) must match the one looked for in shared/ (%s)", key, s.Name, catalog.IWADs[key])
		}
		if len(s.SHA256) != 64 {
			t.Errorf("%s: sha256 of the wad = %q", key, s.SHA256)
		}
		if len(s.ArchiveSHA256) != 64 {
			t.Errorf("%s: sha256 of the archive = %q", key, s.ArchiveSHA256)
		}
		if !strings.HasPrefix(s.URL, "https://") {
			t.Errorf("%s: url = %q", key, s.URL)
		}
	}
}

func TestRequired(t *testing.T) {
	games := []catalog.Game{
		{IWAD: "doom2"},
		{IWADFile: "square1.pk3"},
		{Command: catalog.Command{{"-iwad", "freedoom2"}, {"-file", "mod.pk3"}}},
		{Command: catalog.Command{{"-iwad", "base.pk3"}}},
		{IWAD: "doom2"},
	}
	if got := Required(games); !slices.Equal(got, []string{"doom2", "freedoom2"}) {
		t.Errorf("Required() = %v", got)
	}
}

func TestSearchDirs(t *testing.T) {
	t.Setenv("DOOMWADDIR", "/my/wads")
	dirs := SearchDirs([]string{"/first"})
	if len(dirs) < 3 || dirs[0] != "/first" || dirs[1] != "/my/wads" {
		t.Errorf("wrong search order: %v", dirs)
	}
	if !slices.Contains(dirs, "/usr/share/games/doom") {
		t.Errorf("the system directory is missing: %v", dirs)
	}
}
