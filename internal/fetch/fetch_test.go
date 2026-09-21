package fetch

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
	"strings"
	"testing"
	"time"

	"broom/internal/catalog"
	"broom/internal/store"
)

// writeFile creates a file with that content and returns its file:// URL and its sha256.
func writeFile(t *testing.T, dir, name, content string) (fileURL, sha string) {
	t.Helper()

	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256([]byte(content))
	return "file://" + p, hex.EncodeToString(h[:])
}

// writeZip creates an archive with the given entries and returns its URL and sha256.

// zipBytes builds an archive in memory and returns it with its sha256.
func zipBytes(t *testing.T, entries map[string]string) ([]byte, string) {
	t.Helper()

	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, body := range entries {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), hex.EncodeToString(sum[:])
}

func writeZip(t *testing.T, dir, name string, entries map[string]string) (fileURL, sha string) {
	t.Helper()

	p := filepath.Join(dir, name)
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	for entry, content := range entries {
		e, err := w.Create(entry)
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

	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(b)
	return "file://" + p, hex.EncodeToString(h[:])
}

// testGame builds a valid game with the given files.
func testGame(t *testing.T, files ...catalog.File) catalog.Game {
	t.Helper()

	g := catalog.Game{ID: "a5817a10bfea", Name: "Sample", IWAD: "doom2", Files: files}
	if err := g.Validate(); err != nil {
		t.Fatalf("invalid test game: %v", err)
	}
	return g
}

func read(t *testing.T, p string) string {
	t.Helper()

	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestInstallPlainFiles(t *testing.T) {
	src := t.TempDir()
	l := store.Layout{Root: t.TempDir()}
	modURL, modSHA := writeFile(t, src, "mod.wad", "the wad content")
	patchURL, patchSHA := writeFile(t, src, "fix.deh", "patch")

	g := testGame(t,
		catalog.File{URL: modURL, SHA256: modSHA, Dir: "package"},
		catalog.File{URL: patchURL, SHA256: patchSHA},
	)
	var lines []string
	if err := Install(t.Context(), g, l, Options{Log: func(s string) { lines = append(lines, s) }}); err != nil {
		t.Fatal(err)
	}

	if got := read(t, filepath.Join(l.Files(g.ID), "package", "mod.wad")); got != "the wad content" {
		t.Errorf("content = %q", got)
	}
	if _, err := os.Stat(filepath.Join(l.Files(g.ID), "fix.deh")); err != nil {
		t.Error(err)
	}
	if got := l.InstallState(g); got != store.Installed {
		t.Errorf("state = %v", got)
	}

	state, err := l.ReadState(g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Files) != 2 || state.Files[0] != "package/mod.wad" {
		t.Errorf("installed.json = %+v", state)
	}
	if len(lines) == 0 || !strings.Contains(strings.Join(lines, "\n"), "checking") {
		t.Errorf("log = %v", lines)
	}
	if _, err := os.Stat(filepath.Join(l.Game(g.ID), "files.tmp")); !errors.Is(err, os.ErrNotExist) {
		t.Error("the staging directory was not removed")
	}
}

func TestInstallArchive(t *testing.T) {
	src := t.TempDir()
	l := store.Layout{Root: t.TempDir()}
	zipURL, zipSHA := writeZip(t, src, "mega.zip", map[string]string{
		"mega/MEGA.WAD":   "maps",
		"mega/mega.deh":   "patch",
		"mega/readme.txt": "not needed",
	})

	g := testGame(t, catalog.File{URL: zipURL, SHA256: zipSHA, Load: entries("mega/mega.wad", "mega/mega.deh")})
	if err := Install(t.Context(), g, l, Options{}); err != nil {
		t.Fatal(err)
	}

	// The name in the YAML is lowercase, in the archive it is not: the entry must be found anyway.
	if got := read(t, filepath.Join(l.Files(g.ID), "mega.wad")); got != "maps" {
		t.Errorf("content = %q", got)
	}
	if _, err := os.Stat(filepath.Join(l.Files(g.ID), "readme.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Error("a file that was not in load got extracted")
	}
	if _, err := os.Stat(filepath.Join(l.Files(g.ID), "mega")); !errors.Is(err, os.ErrNotExist) {
		t.Error("the archive's directories must not be recreated")
	}
}

func TestInstallMissingEntry(t *testing.T) {
	src := t.TempDir()
	l := store.Layout{Root: t.TempDir()}
	zipURL, zipSHA := writeZip(t, src, "mega.zip", map[string]string{"other.wad": "x"})

	g := testGame(t, catalog.File{URL: zipURL, SHA256: zipSHA, Load: entries("missing.wad")})
	err := Install(t.Context(), g, l, Options{})
	if err == nil || !strings.Contains(err.Error(), "is not in the archive") {
		t.Fatalf("error = %v", err)
	}
	if got := l.InstallState(g); got != store.NotInstalled {
		t.Errorf("state = %v", got)
	}
}

func TestInstallWrongSha(t *testing.T) {
	src := t.TempDir()
	l := store.Layout{Root: t.TempDir()}
	modURL, modSHA := writeFile(t, src, "mod.wad", "first")

	g := testGame(t, catalog.File{URL: modURL, SHA256: modSHA})
	if err := Install(t.Context(), g, l, Options{}); err != nil {
		t.Fatal(err)
	}

	// Same URL, changed content: the sha256 no longer adds up.
	if err := os.WriteFile(filepath.Join(src, "mod.wad"), []byte("second"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := Install(t.Context(), g, l, Options{})
	if err == nil || !strings.Contains(err.Error(), "sha256") {
		t.Fatalf("error = %v", err)
	}
	if got := read(t, filepath.Join(l.Files(g.ID), "mod.wad")); got != "first" {
		t.Errorf("the previous installation was ruined: %q", got)
	}
}

func TestInstallReplaces(t *testing.T) {
	src := t.TempDir()
	l := store.Layout{Root: t.TempDir()}
	oldURL, oldSHA := writeFile(t, src, "old.wad", "v1")
	newURL, newSHA := writeFile(t, src, "new.wad", "v2")

	first := testGame(t, catalog.File{URL: oldURL, SHA256: oldSHA})
	if err := Install(t.Context(), first, l, Options{}); err != nil {
		t.Fatal(err)
	}
	second := testGame(t, catalog.File{URL: newURL, SHA256: newSHA})
	if err := Install(t.Context(), second, l, Options{}); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(l.Files(first.ID), "old.wad")); !errors.Is(err, os.ErrNotExist) {
		t.Error("the file of the previous version stayed behind")
	}
	if _, err := os.Stat(filepath.Join(l.Files(second.ID), "new.wad")); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(l.Files(second.ID) + ".old"); !errors.Is(err, os.ErrNotExist) {
		t.Error("the .old directory was not removed")
	}
}

func TestInstallConfig(t *testing.T) {
	src := t.TempDir()
	l := store.Layout{Root: t.TempDir()}
	pk3URL, pk3SHA := writeFile(t, src, "game.pk3", "data")
	iniURL, iniSHA := writeFile(t, src, "game.ini", "original settings")

	g := catalog.Game{
		ID: "a5817a10bfea", Name: "Sample",
		Files: []catalog.File{
			{URL: pk3URL, SHA256: pk3SHA},
			{URL: iniURL, SHA256: iniSHA},
		},
		Command: catalog.Command{{"-iwad", "game.pk3"}, {"-config", "game.ini"}},
	}
	if err := g.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := Install(t.Context(), g, l, Options{}); err != nil {
		t.Fatal(err)
	}
	if got := read(t, l.Config(g.ID)); got != "original settings" {
		t.Errorf("config.ini = %q", got)
	}

	// The user's changes have to survive a reinstallation.
	if err := os.WriteFile(l.Config(g.ID), []byte("edited by hand"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Install(t.Context(), g, l, Options{}); err != nil {
		t.Fatal(err)
	}
	if got := read(t, l.Config(g.ID)); got != "edited by hand" {
		t.Errorf("config.ini overwritten: %q", got)
	}
}

func TestVerify(t *testing.T) {
	src := t.TempDir()
	l := store.Layout{Root: t.TempDir()}
	modURL, modSHA := writeFile(t, src, "mod.wad", "content")
	zipURL, zipSHA := writeZip(t, src, "extra.zip", map[string]string{"extra.pk3": "stuff"})

	g := testGame(t,
		catalog.File{URL: modURL, SHA256: modSHA},
		catalog.File{URL: zipURL, SHA256: zipSHA, Load: entries("extra.pk3")},
	)
	if err := Verify(g, l, Options{}); err == nil {
		t.Error("a game that is not installed cannot come out as fine")
	}
	if err := Install(t.Context(), g, l, Options{}); err != nil {
		t.Fatal(err)
	}
	if err := Verify(g, l, Options{}); err != nil {
		t.Fatalf("right after the installation: %v", err)
	}

	// A file copied as it is: changed content is noticed.
	if err := os.WriteFile(filepath.Join(l.Files(g.ID), "mod.wad"), []byte("tampered with"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Verify(g, l, Options{}); err == nil || !strings.Contains(err.Error(), "sha256") {
		t.Errorf("error = %v, expected an sha256 problem", err)
	}

	// A file extracted from an archive: only its presence can be checked.
	if err := os.WriteFile(filepath.Join(l.Files(g.ID), "mod.wad"), []byte("content"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(l.Files(g.ID), "extra.pk3")); err != nil {
		t.Fatal(err)
	}
	if err := Verify(g, l, Options{}); err == nil {
		t.Error("a missing extracted file should have been reported")
	}
}

func TestInstallUnknownTransport(t *testing.T) {
	l := store.Layout{Root: t.TempDir()}
	g := catalog.Game{
		ID: "a5817a10bfea", Name: "Sample", IWAD: "doom2",
		Files: []catalog.File{{URL: "ftp://example.org/mod.wad", SHA256: strings.Repeat("a", 64)}},
	}
	// ftp does not pass validation, but the installation has to refuse it anyway and say why.
	err := Install(t.Context(), g, l, Options{Cache: t.TempDir()})
	if !errors.Is(err, ErrNoDownload) {
		t.Fatalf("error = %v, want ErrNoDownload", err)
	}
}

func TestInstallMalformedMagnet(t *testing.T) {
	l := store.Layout{Root: t.TempDir()}
	g := catalog.Game{
		ID: "a5817a10bfea", Name: "Sample", IWAD: "doom2",
		Files: []catalog.File{{
			URL:  "magnet:?xt=urn:btih:abc",
			Load: []catalog.LoadEntry{{Path: "mod.wad", SHA256: strings.Repeat("a", 64)}},
		}},
	}
	// The infohash is three characters long: the transport is there, but the magnet does not stand up.
	err := Install(t.Context(), g, l, Options{Cache: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "infohash") {
		t.Fatalf("error = %v, expected an infohash problem", err)
	}
}

func TestInstallFromNetwork(t *testing.T) {
	content := []byte(strings.Repeat("maps", 1000))
	sum := sha256.Sum256(content)
	sha := hex.EncodeToString(sum[:])

	var requests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		http.ServeContent(w, r, "mod.wad", time.Unix(0, 0), strings.NewReader(string(content)))
	}))
	defer srv.Close()

	cache := t.TempDir()
	l := store.Layout{Root: t.TempDir()}
	g := testGame(t, catalog.File{URL: srv.URL + "/mod.wad", SHA256: sha})

	if err := Install(t.Context(), g, l, Options{Cache: cache}); err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(l.Files(g.ID), "mod.wad")
	if b := read(t, installed); b != string(content) {
		t.Error("the installed file does not match")
	}

	// The download went in as a hard link, so the cache entry and the installed file are one file
	// on the disk under two names. Keeping it costs nothing, which is why it is kept.
	cached := filepath.Join(cache, sha)
	a, err := os.Stat(cached)
	if err != nil {
		t.Fatalf("a download that costs nothing to keep had to stay: %v", err)
	}
	b, err := os.Stat(installed)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(a, b) {
		t.Error("the cache entry should be the installed file under another name, not a second copy")
	}

	// And because it stayed, installing it again asks nothing of the network.
	before := requests
	l2 := store.Layout{Root: t.TempDir()}
	if err := Install(t.Context(), g, l2, Options{Cache: cache}); err != nil {
		t.Fatal(err)
	}
	if requests != before {
		t.Errorf("it downloaded again: requests %d -> %d", before, requests)
	}
}

// An archive is the one thing that cannot be shared with what comes out of it: the extracted file
// is a second copy of those bytes whatever happens. That is the case sweeping is for.
func TestArchiveIsSweptOnceExtracted(t *testing.T) {
	archive, sha := zipBytes(t, map[string]string{"mod.wad": "maps and maps"})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "mod.zip", time.Unix(0, 0), bytes.NewReader(archive))
	}))
	defer srv.Close()

	cache := t.TempDir()
	l := store.Layout{Root: t.TempDir()}
	g := testGame(t, catalog.File{URL: srv.URL + "/mod.zip", SHA256: sha, Load: entries("mod.wad")})

	if err := Install(t.Context(), g, l, Options{Cache: cache}); err != nil {
		t.Fatal(err)
	}
	if b := read(t, filepath.Join(l.Files(g.ID), "mod.wad")); b != "maps and maps" {
		t.Error("the extracted file does not match")
	}
	if _, err := os.Stat(filepath.Join(cache, sha)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the archive was a second copy of the game and had to go: %v", err)
	}
}

// An archive shared by several games stays until the last of them has it: that is what makes the
// three Ashes episodes cost one download of their package instead of three.
func TestSharedArchiveStaysUntilTheLastGame(t *testing.T) {
	archive, sha := zipBytes(t, map[string]string{"mod.wad": "maps and maps"})

	var requests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		http.ServeContent(w, r, "mod.zip", time.Unix(0, 0), bytes.NewReader(archive))
	}))
	defer srv.Close()

	cache := t.TempDir()
	l := store.Layout{Root: t.TempDir()}
	file := catalog.File{URL: srv.URL + "/mod.zip", SHA256: sha, Load: entries("mod.wad")}
	first, second := testGame(t, file), testGame(t, file)
	second.ID = "0123456789ab"
	games := []catalog.Game{first, second}

	if err := Install(t.Context(), first, l, Options{Cache: cache, Keep: KeepShared(games, l)}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cache, sha)); err != nil {
		t.Fatalf("the other game still needs it, it had to stay: %v", err)
	}

	before := requests
	if err := Install(t.Context(), second, l, Options{Cache: cache, Keep: KeepShared(games, l)}); err != nil {
		t.Fatal(err)
	}
	if requests != before {
		t.Errorf("the second game had to find it in the cache: requests %d -> %d", before, requests)
	}
	if _, err := os.Stat(filepath.Join(cache, sha)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("with both installed nobody needs it any more: %v", err)
	}
}

// The user's own files are copied and never linked. Linking would make the installed game the very
// bytes of their file, so saving a new version over it would change an installed game behind
// broom's back and the sha256 checked at installation would stop meaning anything.
func TestTheUsersOwnFilesAreCopiedNotLinked(t *testing.T) {
	src := t.TempDir()
	l := store.Layout{Root: t.TempDir()}
	modURL, modSHA := writeFile(t, src, "mod.wad", "first")

	g := testGame(t, catalog.File{URL: modURL, SHA256: modSHA})
	if err := Install(t.Context(), g, l, Options{}); err != nil {
		t.Fatal(err)
	}

	a, err := os.Stat(filepath.Join(src, "mod.wad"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.Stat(filepath.Join(l.Files(g.ID), "mod.wad"))
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(a, b) {
		t.Fatal("the installed file must not be the user's own file under another name")
	}
}

// What is swept is only what broom itself downloaded. A file:// source is one of the user's own
// files and Install is handed its real path: deleting that would be deleting their data.
func TestSweepLeavesTheUsersOwnFilesAlone(t *testing.T) {
	content := []byte(strings.Repeat("maps", 100))
	sum := sha256.Sum256(content)
	sha := hex.EncodeToString(sum[:])

	own := filepath.Join(t.TempDir(), "mod.wad")
	if err := os.WriteFile(own, content, 0o644); err != nil {
		t.Fatal(err)
	}

	l := store.Layout{Root: t.TempDir()}
	g := testGame(t, catalog.File{URL: "file://" + filepath.ToSlash(own), SHA256: sha})
	if err := Install(t.Context(), g, l, Options{Cache: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(own); err != nil {
		t.Errorf("the user's own file was deleted: %v", err)
	}
}

// A download that did not end in an installation stays where it is: that is what the next attempt
// resumes from instead of starting the transfer over.
func TestAFailedInstallKeepsTheDownload(t *testing.T) {
	content := []byte(strings.Repeat("maps", 1000))
	sum := sha256.Sum256(content)
	sha := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "mod.zip", time.Unix(0, 0), strings.NewReader(string(content)))
	}))
	defer srv.Close()

	cache := t.TempDir()
	l := store.Layout{Root: t.TempDir()}
	// An archive that is not one: the download succeeds and matches its hash, opening it does not.
	g := testGame(t, catalog.File{URL: srv.URL + "/mod.zip", SHA256: sha, Load: []catalog.LoadEntry{{Path: "mod.wad"}}})

	if err := Install(t.Context(), g, l, Options{Cache: cache}); err == nil {
		t.Fatal("installing something that is not an archive had to fail")
	}
	if _, err := os.Stat(filepath.Join(cache, sha)); err != nil {
		t.Errorf("the download had to stay so the next attempt does not start over: %v", err)
	}
}

func TestSafeJoin(t *testing.T) {
	root := "/data/games/abc/files"
	if _, err := safeJoin(root, "mega/mod.wad"); err != nil {
		t.Errorf("legitimate path rejected: %v", err)
	}
	for _, rel := range []string{"../outside.wad", "/etc/passwd", "mega/../../outside.wad"} {
		if _, err := safeJoin(root, rel); err == nil {
			t.Errorf("%q should have been rejected", rel)
		}
	}
}

// entries builds load entries with no hash of their own, like the plain strings in the YAML.
func entries(paths ...string) []catalog.LoadEntry {
	out := make([]catalog.LoadEntry, 0, len(paths))
	for _, p := range paths {
		out = append(out, catalog.LoadEntry{Path: p})
	}
	return out
}
