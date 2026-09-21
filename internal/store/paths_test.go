package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"broom/internal/catalog"
)

func TestDataDir(t *testing.T) {
	t.Setenv("HOME", "/home/sample")

	tests := []struct {
		name string
		xdg  string
		want string
	}{
		{"absolute XDG_DATA_HOME", "/data", "/data/broom"},
		{"relative XDG_DATA_HOME ignored", "data", "/home/sample/.local/share/broom"},
		{"empty XDG_DATA_HOME", "", "/home/sample/.local/share/broom"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("XDG_DATA_HOME", tt.xdg)
			got, err := DataDir()
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("DataDir() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestInstallState(t *testing.T) {
	l := Layout{Root: t.TempDir()}
	sha := strings.Repeat("a", 64)
	g := catalog.Game{
		ID:      "a5817a10bfea",
		Name:    "Sample",
		Files:   []catalog.File{{URL: "file:///p/game.pk3", SHA256: sha, Dir: "package"}},
		Command: catalog.Command{{"-iwad", "package/game.pk3"}},
	}
	if err := g.Validate(); err != nil {
		t.Fatal(err)
	}

	if got := l.InstallState(g); got != NotInstalled {
		t.Errorf("with no installed.json = %v", got)
	}

	if err := l.WriteState(g.ID, State{Sources: []string{sha}, Files: []string{"package/game.pk3"}}); err != nil {
		t.Fatal(err)
	}
	if got := l.InstallState(g); got != NotInstalled {
		t.Errorf("with the files missing = %v", got)
	}

	if err := os.MkdirAll(filepath.Join(l.Files(g.ID), "package"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(l.Files(g.ID), "package", "game.pk3"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := l.InstallState(g); got != Installed {
		t.Errorf("with everything in place = %v", got)
	}

	g.Files[0].SHA256 = strings.Repeat("b", 64)
	if got := l.InstallState(g); got != Outdated {
		t.Errorf("with the sha256 changed = %v", got)
	}

	state, err := l.ReadState(g.ID)
	if err != nil || len(state.Files) != 1 || state.Files[0] != "package/game.pk3" {
		t.Errorf("ReadState() = %+v, %v", state, err)
	}
	if entries, _ := os.ReadDir(l.Game(g.ID)); len(entries) != 2 { // files/ and installed.json
		t.Errorf("leftovers in the game directory: %v", entries)
	}
}

func TestRemove(t *testing.T) {
	for _, keepSaves := range []bool{false, true} {
		t.Run(map[bool]string{false: "everything", true: "keeping the saves"}[keepSaves], func(t *testing.T) {
			l := Layout{Root: t.TempDir()}
			id := "a5817a10bfea"
			for _, d := range []string{l.Files(id), l.Saves(id), l.Screenshots(id)} {
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			for _, f := range []string{
				filepath.Join(l.Files(id), "mod.wad"),
				filepath.Join(l.Saves(id), "save01.zds"),
				l.Config(id), l.Log(id),
			} {
				if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := l.WriteState(id, State{Sources: []string{"x"}}); err != nil {
				t.Fatal(err)
			}

			if err := l.Remove(id, keepSaves); err != nil {
				t.Fatal(err)
			}
			for _, p := range []string{l.Files(id), l.Config(id), l.Log(id), l.StateFile(id)} {
				if _, err := os.Stat(p); !os.IsNotExist(err) {
					t.Errorf("%s should have gone", p)
				}
			}
			_, err := os.Stat(filepath.Join(l.Saves(id), "save01.zds"))
			if keepSaves && err != nil {
				t.Errorf("the saves should have stayed: %v", err)
			}
			if !keepSaves && !os.IsNotExist(err) {
				t.Error("the saves should have gone")
			}
		})
	}
}

func TestInstallStateWithNoFiles(t *testing.T) {
	l := Layout{Root: t.TempDir()}
	g := catalog.Game{
		ID:      "3f2a19c4be70",
		Name:    "Freedoom Phase 2",
		Command: catalog.Command{{"-iwad", "freedoom2"}},
	}
	if err := g.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := l.InstallState(g); got != Installed {
		t.Errorf("a game with no files has nothing to install: %v", got)
	}
}

func TestInstallStrings(t *testing.T) {
	for _, tt := range []struct {
		state Install
		human string
		key   string
	}{
		{NotInstalled, "not installed", "not_installed"},
		{Outdated, "needs updating", "outdated"},
		{Installed, "installed", "installed"},
	} {
		if tt.state.String() != tt.human || tt.state.Key() != tt.key {
			t.Errorf("%d: %q/%q", tt.state, tt.state.String(), tt.state.Key())
		}
	}
}

func TestDownloadsDir(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", "/cache")
	got, err := DownloadsDir()
	if err != nil {
		t.Fatal(err)
	}
	if want := "/cache/broom/downloads"; got != want {
		t.Errorf("DownloadsDir() = %q, want %q", got, want)
	}
}

func TestLayout(t *testing.T) {
	l := Layout{Root: "/data/broom"}
	tests := []struct{ got, want string }{
		{l.Shared(), "/data/broom/shared"},
		{l.Game("a5817a10bfea"), "/data/broom/games/a5817a10bfea"},
		{l.Files("a5817a10bfea"), "/data/broom/games/a5817a10bfea/files"},
		{l.Saves("a5817a10bfea"), "/data/broom/games/a5817a10bfea/saves"},
		{l.Screenshots("a5817a10bfea"), "/data/broom/games/a5817a10bfea/screenshots"},
		{l.Config("a5817a10bfea"), "/data/broom/games/a5817a10bfea/config.ini"},
		{l.Log("a5817a10bfea"), "/data/broom/games/a5817a10bfea/last-run.log"},
		{l.StateFile("a5817a10bfea"), "/data/broom/games/a5817a10bfea/installed.json"},
	}
	for _, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("%q, want %q", tt.got, tt.want)
		}
	}
}
