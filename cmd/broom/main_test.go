package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"broom/internal/store"
)

const testSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// testEnv prepares a catalogue with one standalone game and an empty data directory, and returns
// the catalogue directory and the path of a fake engine.
func testEnv(t *testing.T) (catalogDir, fakeEngine string) {
	t.Helper()

	// The catalogue downloaded on this machine must not leak into the tests.
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	catalogDir = t.TempDir()
	game := `id: a5817a10bfea
name: Sample
files:
  - url: file:///p/game.pk3
    sha256: "` + testSHA + `"
command:
  - [-iwad, game.pk3]
`
	if err := os.WriteFile(filepath.Join(catalogDir, "sample.yaml"), []byte(game), 0o644); err != nil {
		t.Fatal(err)
	}

	fakeEngine = filepath.Join(t.TempDir(), "uzdoom")
	if err := os.WriteFile(fakeEngine, []byte("#!/bin/sh\necho started \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	return catalogDir, fakeEngine
}

// install fakes a complete installation of the game.
func install(t *testing.T, id string) store.Layout {
	t.Helper()

	data, err := store.DataDir()
	if err != nil {
		t.Fatal(err)
	}
	l := store.Layout{Root: data}
	if err := os.MkdirAll(l.Files(id), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(l.Files(id), "game.pk3"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := l.WriteState(id, store.State{Sources: []string{testSHA}, Files: []string{"game.pk3"}}); err != nil {
		t.Fatal(err)
	}
	return l
}

func TestListJSON(t *testing.T) {
	dir, fake := testEnv(t)

	var stdout, stderr bytes.Buffer
	if code := run([]string{"list", "--json", "--catalog", dir, "--engine", fake}, &stdout, &stderr); code != exitOK {
		t.Fatalf("code = %d, stderr = %s", code, stderr.String())
	}

	var out jsonOutput
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, stdout.String())
	}
	// My game plus the two built-in ones (Freedoom Phase 1 and 2).
	if out.Schema != 1 || len(out.Games) != 3 || len(out.Problems) != 0 {
		t.Fatalf("output = %+v", out)
	}
	if out.Engine == nil || out.Engine.Command[0] != fake {
		t.Errorf("engine = %+v", out.Engine)
	}

	g, ok := findJSONGame(out.Games, "a5817a10bfea")
	if !ok {
		t.Fatalf("the user's game is missing: %+v", out.Games)
	}
	if g.Name != "Sample" {
		t.Errorf("game = %+v", g)
	}
	if g.Install != "not_installed" || g.Playable {
		t.Errorf("state = %q, playable = %v", g.Install, g.Playable)
	}
	if g.IWAD != "" || !g.IWADReady {
		t.Errorf("a game bringing its own IWAD must not ask for one: %+v", g)
	}
	if len(g.Files) != 1 || g.Files[0] != "game.pk3" {
		t.Errorf("files = %v", g.Files)
	}
	if len(g.Args) < 2 || g.Args[0] != "-iwad" || !strings.HasSuffix(g.Args[1], "/files/game.pk3") {
		t.Errorf("args = %v", g.Args)
	}

	// After the installation the game comes out as playable.
	install(t, g.ID)
	stdout.Reset()
	if code := run([]string{"list", "--json", "--catalog", dir, "--engine", fake}, &stdout, &stderr); code != exitOK {
		t.Fatal(stderr.String())
	}
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	g, _ = findJSONGame(out.Games, "a5817a10bfea")
	if g.Install != "installed" || !g.Playable {
		t.Errorf("after the installation: %+v", g)
	}
}

// findJSONGame looks a game up by id in the JSON output.
func findJSONGame(games []jsonGame, id string) (jsonGame, bool) {
	for _, g := range games {
		if g.ID == id {
			return g, true
		}
	}
	return jsonGame{}, false
}

func TestListText(t *testing.T) {
	dir, fake := testEnv(t)

	var stdout, stderr bytes.Buffer
	if code := run([]string{"list", "--catalog", dir, "--engine", fake}, &stdout, &stderr); code != exitOK {
		t.Fatalf("code = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "not installed") || !strings.Contains(stdout.String(), "Sample") {
		t.Errorf("output = %q", stdout.String())
	}
}

func TestPlay(t *testing.T) {
	dir, fake := testEnv(t)

	var stdout, stderr bytes.Buffer
	if code := run([]string{"play", "--catalog", dir, "--engine", fake, "a5817a10bfea"}, &stdout, &stderr); code != exitNotReady {
		t.Fatalf("game not installed: code = %d, stderr = %s", code, stderr.String())
	}

	l := install(t, "a5817a10bfea")
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"play", "--catalog", dir, "--engine", fake, "a5817a10bfea"}, &stdout, &stderr); code != exitOK {
		t.Fatalf("code = %d, stderr = %s", code, stderr.String())
	}
	log, err := os.ReadFile(l.Log("a5817a10bfea"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(log), "started") || !strings.Contains(string(log), "-savedir") {
		t.Errorf("log = %q", log)
	}
	if _, err := os.Stat(l.Saves("a5817a10bfea")); err != nil {
		t.Errorf("the saves directory was not created: %v", err)
	}
}

func TestPlayEngineError(t *testing.T) {
	dir, _ := testEnv(t)
	install(t, "a5817a10bfea")

	broken := filepath.Join(t.TempDir(), "uzdoom")
	if err := os.WriteFile(broken, []byte("#!/bin/sh\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"play", "--catalog", dir, "--engine", broken, "a5817a10bfea"}, &stdout, &stderr); code != exitEngineErr {
		t.Fatalf("code = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "code 3") {
		t.Errorf("stderr = %q", stderr.String())
	}
}

func TestExitCodes(t *testing.T) {
	dir, fake := testEnv(t)

	tests := []struct {
		name string
		args []string
		want int
	}{
		{"unknown command", []string{"boh"}, exitUsage},
		// With no arguments the TUI opens, which cannot be started in the tests: not a case for here.
		{"tui with extra arguments", []string{"tui", "--catalog", dir, "boh"}, exitUsage},
		{"play with no id", []string{"play", "--catalog", dir}, exitUsage},
		{"game that does not exist", []string{"play", "--catalog", dir, "--engine", fake, "zzzzzzzzzzzz"}, exitNoGame},
		{"cmdline on a game that does not exist", []string{"cmdline", "--catalog", dir, "zzzzzzzzzzzz"}, exitNoGame},
		// A directory that does not exist is not fatal: the built-in games remain and the problem is reported.
		{"catalogue that does not exist", []string{"list", "--catalog", filepath.Join(dir, "missing")}, exitOK},
		{"help", []string{"help"}, exitOK},
		{"newid", []string{"newid"}, exitOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(tt.args, &stdout, &stderr); code != tt.want {
				t.Errorf("code = %d, want %d (stderr: %s)", code, tt.want, stderr.String())
			}
		})
	}
}

// A full round with local files: installation, launch and reinstallation.
func TestInstallAndPlay(t *testing.T) {
	_, fake := testEnv(t)

	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "game.pk3"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256Of(t, filepath.Join(src, "game.pk3"))
	catalogDir := t.TempDir()
	game := "id: a5817a10bfea\nname: Sample\nfiles:\n  - url: file://" + filepath.Join(src, "game.pk3") +
		"\n    sha256: \"" + sum + "\"\n    dir: package\ncommand:\n  - [-iwad, package/game.pk3]\n"
	if err := os.WriteFile(filepath.Join(catalogDir, "sample.yaml"), []byte(game), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{"install", "--catalog", catalogDir, "a5817a10bfea"}, &stdout, &stderr); code != exitOK {
		t.Fatalf("install: code = %d, stderr = %s", code, stderr.String())
	}
	data, _ := store.DataDir()
	l := store.Layout{Root: data}
	if got := readFile(t, filepath.Join(l.Files("a5817a10bfea"), "package", "game.pk3")); got != "data" {
		t.Errorf("installed file = %q", got)
	}

	stdout.Reset()
	if code := run([]string{"install", "--catalog", catalogDir, "a5817a10bfea"}, &stdout, &stderr); code != exitOK {
		t.Fatalf("second install: code = %d", code)
	}
	if !strings.Contains(stdout.String(), "already installed") {
		t.Errorf("output = %q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"play", "--catalog", catalogDir, "--engine", fake, "a5817a10bfea"}, &stdout, &stderr); code != exitOK {
		t.Fatalf("play: code = %d, stderr = %s", code, stderr.String())
	}
	log := readFile(t, l.Log("a5817a10bfea"))
	if !strings.Contains(log, "package/game.pk3") || !strings.Contains(log, "-noautoload") {
		t.Errorf("log = %q", log)
	}
}

func sha256Of(t *testing.T, p string) string {
	t.Helper()

	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func readFile(t *testing.T, p string) string {
	t.Helper()

	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPlayMissingIWAD(t *testing.T) {
	dir, fake := testEnv(t)
	game := `id: f61d24aa7cab
name: Needs doom2
files:
  - url: file:///p/mod.wad
    sha256: "` + testSHA + `"
command:
  - [-iwad, doom2]
  - [-file, mod.wad]
`
	if err := os.WriteFile(filepath.Join(dir, "doom2.yaml"), []byte(game), 0o644); err != nil {
		t.Fatal(err)
	}
	data, _ := store.DataDir()
	l := store.Layout{Root: data}
	if err := os.MkdirAll(l.Files("f61d24aa7cab"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(l.Files("f61d24aa7cab"), "mod.wad"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := l.WriteState("f61d24aa7cab", store.State{Sources: []string{testSHA}, Files: []string{"mod.wad"}}); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{"play", "--catalog", dir, "--engine", fake, "f61d24aa7cab"}, &stdout, &stderr); code != exitNoIWAD {
		t.Fatalf("code = %d, stderr = %s", code, stderr.String())
	}
}
