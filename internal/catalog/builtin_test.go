package catalog

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestBuiltin(t *testing.T) {
	games := Builtin()
	if len(games) != 2 {
		t.Fatalf("built-in games = %d", len(games))
	}
	for _, g := range games {
		if err := g.Validate(); err != nil {
			t.Errorf("%s is not valid: %v", g.ID, err)
		}
		if len(g.Files) != 0 {
			t.Errorf("%s: the built-in games have no files of their own", g.ID)
		}
		if g.IWADKey() == "" {
			t.Errorf("%s: it must use a standard IWAD", g.ID)
		}
		if g.Source != "(built-in)" {
			t.Errorf("%s: Source = %q", g.ID, g.Source)
		}
	}
	if got := []string{games[0].IWADKey(), games[1].IWADKey()}; !slices.Contains(got, "freedoom1") || !slices.Contains(got, "freedoom2") {
		t.Errorf("IWADs of the built-in games = %v", got)
	}
}

func TestLoadAll(t *testing.T) {
	dir := t.TempDir()
	mine := `id: f61d24aa7cab
name: My Game
files:
  - url: file:///p/mod.wad
    sha256: "` + strings.Repeat("a", 64) + `"
command:
  - [-iwad, doom2]
  - [-file, mod.wad]
`
	if err := os.WriteFile(filepath.Join(dir, "mine.yaml"), []byte(mine), 0o644); err != nil {
		t.Fatal(err)
	}

	games, problems, err := LoadAll(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(problems) != 0 {
		t.Errorf("problems = %+v", problems)
	}
	if len(games) != 3 { // mine plus the two built-in ones
		t.Fatalf("games = %d", len(games))
	}

	// A user entry with the same id as a built-in one must take precedence.
	overridden := strings.Replace(mine, "f61d24aa7cab", "6939d3dd7aad", 1)
	if err := os.WriteFile(filepath.Join(dir, "mine.yaml"), []byte(overridden), 0o644); err != nil {
		t.Fatal(err)
	}
	games, _, err = LoadAll(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(games) != 2 {
		t.Fatalf("games = %d", len(games))
	}
	for _, g := range games {
		if g.ID == "6939d3dd7aad" && g.Name != "My Game" {
			t.Errorf("the user entry did not take precedence: %q", g.Name)
		}
	}
}

func TestLoadAllMissingDir(t *testing.T) {
	games, problems, err := LoadAll(filepath.Join(t.TempDir(), "missing"), "")
	if err != nil {
		t.Fatalf("a missing directory must not be a fatal error: %v", err)
	}
	if len(games) != 2 {
		t.Errorf("the built-in games must remain: %d", len(games))
	}
	if len(problems) != 1 || !strings.Contains(problems[0].Err.Error(), "does not exist") {
		t.Errorf("problems = %+v", problems)
	}
}

// Nobody has to create the default directory, so a fresh machine has nothing to be told.
func TestLoadAllMissingDefaultDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("AppData", filepath.Join(home, "config"))
	dir, err := DefaultDir()
	if err != nil {
		t.Fatal(err)
	}

	games, problems, err := LoadAll(dir, "")
	if err != nil || len(problems) != 0 || len(games) != 2 {
		t.Errorf("never created: %d games, problems %+v, err %v", len(games), problems, err)
	}

	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "gone"), dir); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	if _, problems, err = LoadAll(dir, ""); err != nil || len(problems) != 1 {
		t.Errorf("broken link: problems %+v, err %v", problems, err)
	}
}

// The three layers and their order: what the user wrote wins over what was downloaded, which wins
// over what is built in. One rule at both joins, so that a correction made by hand is not undone
// by the next update.
func TestLoadAllPrecedence(t *testing.T) {
	const id = "e9feb1324fbf"
	dir := t.TempDir()

	bundle := filepath.Join(t.TempDir(), "catalog.yaml")
	write := func(name string) {
		t.Helper()
		g := fmt.Sprintf("id: %s\nname: %s\niwad: doom2\nfiles:\n  - url: https://example.org/mod.zip\n    sha256: \"%s\"\n    load: [mod.wad]\n",
			id, name, strings.Repeat("a", 64))
		if err := os.WriteFile(bundle, []byte(g), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Downloaded alone: it is what shows.
	write("from the download")
	games, _, err := LoadAll(dir, bundle)
	if err != nil {
		t.Fatal(err)
	}
	if got := byID(games, id); got == nil || got.Name != "from the download" {
		t.Fatalf("games = %+v", games)
	}

	// The user's file with the same id wins over it.
	user := fmt.Sprintf("id: %s\nname: mine\niwad: doom2\nfiles:\n  - url: https://example.org/mod.zip\n    sha256: \"%s\"\n    load: [mod.wad]\n",
		id, strings.Repeat("b", 64))
	if err := os.WriteFile(filepath.Join(dir, "mine.yaml"), []byte(user), 0o644); err != nil {
		t.Fatal(err)
	}
	games, _, err = LoadAll(dir, bundle)
	if err != nil {
		t.Fatal(err)
	}
	if got := byID(games, id); got == nil || got.Name != "mine" {
		t.Errorf("the user's entry did not win: %+v", got)
	}

	// And the built-in games are still there underneath.
	if byID(games, Builtin()[0].ID) == nil {
		t.Error("the built-in games disappeared")
	}
}

// A downloaded catalogue that cannot be read is reported, not fatal: it is somebody else's file,
// and a broken one must not stop broom from starting on what it already has.
func TestABrokenDownloadedCatalogueIsOnlyAProblem(t *testing.T) {
	bundle := filepath.Join(t.TempDir(), "catalog.yaml")
	if err := os.WriteFile(bundle, []byte("this is not a game\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	games, problems, err := LoadAll(t.TempDir(), bundle)
	if err != nil {
		t.Fatalf("it must not be fatal: %v", err)
	}
	if len(games) != len(Builtin()) {
		t.Errorf("the built-in games had to remain: %d", len(games))
	}
	if len(problems) == 0 {
		t.Error("and the fact had to be reported")
	}
}

// Nothing downloaded is the ordinary state of a machine that never fetched one, and says nothing.
func TestNoDownloadedCatalogueIsNotAProblem(t *testing.T) {
	_, problems, err := LoadAll(t.TempDir(), filepath.Join(t.TempDir(), "never-fetched.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems {
		if strings.Contains(p.Path, "never-fetched") {
			t.Errorf("it complained about a catalogue that was never fetched: %v", p)
		}
	}
}

func byID(games []Game, id string) *Game {
	for i := range games {
		if games[i].ID == id {
			return &games[i]
		}
	}
	return nil
}
