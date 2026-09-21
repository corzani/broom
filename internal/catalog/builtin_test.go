package catalog

import (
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

	games, problems, err := LoadAll(dir)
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
	games, _, err = LoadAll(dir)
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
	games, problems, err := LoadAll(filepath.Join(t.TempDir(), "missing"))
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
