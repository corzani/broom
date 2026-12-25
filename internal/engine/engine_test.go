package engine

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"broom/internal/catalog"
	"broom/internal/store"
)

func TestArgs(t *testing.T) {
	l := store.Layout{Root: "/data"}
	sha := strings.Repeat("a", 64)

	tests := []struct {
		name string
		game catalog.Game
		want []string
	}{
		{
			name: "megawad with patches and options",
			game: catalog.Game{
				ID: "f61d24aa7cab", Name: "Mega", IWAD: "doom2",
				Files: []catalog.File{
					{URL: "https://example.org/mod.zip", SHA256: sha, Load: entries("mod/mod.wad", "mod/mod.deh")},
					{URL: "https://example.org/extra.pk3", SHA256: sha},
					{URL: "https://example.org/fix.bex", SHA256: sha},
				},
				Launch: catalog.Launch{Skill: 4, Map: "MAP07", Args: []string{"-nolights"}},
			},
			want: []string{
				"-iwad", "/data/shared/doom2.wad",
				"-file", "/data/games/f61d24aa7cab/files/mod.wad", "/data/games/f61d24aa7cab/files/extra.pk3",
				"-deh", "/data/games/f61d24aa7cab/files/mod.deh",
				"-bex", "/data/games/f61d24aa7cab/files/fix.bex",
				"-skill", "4",
				"-nolights",
				"+map", "MAP07",
				"-noautoload",
				"-savedir", "/data/games/f61d24aa7cab/saves",
				"-shotdir", "/data/games/f61d24aa7cab/screenshots",
			},
		},
		{
			name: "standalone: the game is the IWAD",
			game: catalog.Game{
				ID: "a5817a10bfea", Name: "Square", IWADFile: "square1.pk3",
				Files: []catalog.File{{URL: "file:///games/square1.pk3", SHA256: sha}},
			},
			want: []string{
				"-iwad", "/data/games/a5817a10bfea/files/square1.pk3",
				"-noautoload",
				"-savedir", "/data/games/a5817a10bfea/saves",
				"-shotdir", "/data/games/a5817a10bfea/screenshots",
			},
		},
		{
			name: "files in subdirectories",
			game: catalog.Game{
				ID: "bbbbbbbbbbbb", Name: "With dirs", IWADFile: "base/base.pk3",
				Files: []catalog.File{
					{URL: "file:///games/base.pk3", SHA256: sha, Dir: "base"},
					{URL: "file:///games/addon.pk3", SHA256: sha, Dir: "extra/stuff"},
				},
			},
			want: []string{
				"-iwad", "/data/games/bbbbbbbbbbbb/files/base/base.pk3",
				"-file", "/data/games/bbbbbbbbbbbb/files/extra/stuff/addon.pk3",
				"-noautoload",
				"-savedir", "/data/games/bbbbbbbbbbbb/saves",
				"-shotdir", "/data/games/bbbbbbbbbbbb/screenshots",
			},
		},
		{
			name: "package with several pk3 in order",
			game: catalog.Game{
				ID: "e9feb1324fbf", Name: "Ashes", IWAD: "freedoom2",
				Files: []catalog.File{
					{URL: "file:///ashes/AshesSAMenu.pk3", SHA256: sha},
					{URL: "file:///ashes/lightmodepatch.pk3", SHA256: sha},
					{URL: "file:///ashes/Ashes2063Enriched2_23.pk3", SHA256: sha},
				},
			},
			want: []string{
				"-iwad", "/data/shared/freedoom2.wad",
				"-file",
				"/data/games/e9feb1324fbf/files/AshesSAMenu.pk3",
				"/data/games/e9feb1324fbf/files/lightmodepatch.pk3",
				"/data/games/e9feb1324fbf/files/Ashes2063Enriched2_23.pk3",
				"-noautoload",
				"-savedir", "/data/games/e9feb1324fbf/saves",
				"-shotdir", "/data/games/e9feb1324fbf/screenshots",
			},
		},
		{
			name: "explicit command, with the game's own configuration",
			game: catalog.Game{
				ID: "863d3db8fb74", Name: "Ashes",
				Files: []catalog.File{
					{URL: "file:///a/AshesSAMenu.pk3", SHA256: sha},
					{URL: "file:///a/Ashes2063Enriched2_23.pk3", SHA256: sha, Dir: "episode"},
					{URL: "file:///a/gzdoom-ashes.ini", SHA256: sha},
				},
				Command: catalog.Command{
					{"-iwad", "freedoom2"},
					{"-config", "gzdoom-ashes.ini"},
					{"-file", "AshesSAMenu.pk3", "episode/Ashes2063Enriched2_23.pk3"},
					{"-skill", "3"},
					{"+set", "compatmode", "2"},
				},
			},
			want: []string{
				"-iwad", "/data/shared/freedoom2.wad",
				"-config", "/data/games/863d3db8fb74/config.ini",
				"-file", "/data/games/863d3db8fb74/files/AshesSAMenu.pk3", "/data/games/863d3db8fb74/files/episode/Ashes2063Enriched2_23.pk3",
				"-skill", "3",
				"+set", "compatmode", "2",
				"-noautoload",
				"-savedir", "/data/games/863d3db8fb74/saves",
				"-shotdir", "/data/games/863d3db8fb74/screenshots",
			},
		},
		{
			name: "command that already asks for -noautoload",
			game: catalog.Game{
				ID: "c468083625e8", Name: "Standalone",
				Files:   []catalog.File{{URL: "file:///g/square1.pk3", SHA256: sha}},
				Command: catalog.Command{{"-iwad", "square1.pk3"}, {"-noautoload"}},
			},
			want: []string{
				"-iwad", "/data/games/c468083625e8/files/square1.pk3",
				"-noautoload",
				"-savedir", "/data/games/c468083625e8/saves",
				"-shotdir", "/data/games/c468083625e8/screenshots",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.game.Validate(); err != nil {
				t.Fatalf("invalid test game: %v", err)
			}
			if got := Args(tt.game, l); !slices.Equal(got, tt.want) {
				t.Errorf("Args() =\n  %q\nwant\n  %q", got, tt.want)
			}
		})
	}
}

func TestArgv(t *testing.T) {
	e := Engine{Command: []string{"flatpak", "run", FlatpakID}}
	g := catalog.Game{ID: "a5817a10bfea", IWADFile: "square1.pk3", Files: []catalog.File{{URL: "file:///g/square1.pk3"}}}
	got := e.Argv(g, store.Layout{Root: "/data"})
	if !slices.Equal(got[:4], []string{"flatpak", "run", FlatpakID, "-iwad"}) {
		t.Errorf("Argv() = %q", got)
	}
	if len(e.Command) != 3 {
		t.Errorf("Argv modified Command: %q", e.Command)
	}
}

func TestCheckPaths(t *testing.T) {
	root := t.TempDir()
	l := store.Layout{Root: root}
	g := catalog.Game{ID: "a5817a10bfea"}

	ok := []string{
		"-iwad", filepath.Join(l.Shared(), "doom2.wad"),
		"-file", filepath.Join(l.Files(g.ID), "mega", "mod.wad"),
		"-savedir", l.Saves(g.ID),
		"+map", "MAP01", // values that are not absolute paths are ignored
	}
	if err := CheckPaths(ok, g, l); err != nil {
		t.Errorf("legitimate paths rejected: %v", err)
	}

	outside := []string{"-file", "/etc/passwd"}
	if err := CheckPaths(outside, g, l); err == nil {
		t.Error("a path outside the directories should have been rejected")
	}

	for _, relative := range []string{"../../outside.wad", "sub/outside.wad", `..\outside.wad`, "~/outside.wad"} {
		if err := CheckPaths([]string{"-file", relative}, g, l); err == nil {
			t.Errorf("the relative path %q should have been rejected", relative)
		}
	}

	otherGame := []string{"-file", filepath.Join(l.Files("bbbbbbbbbbbb"), "mod.wad")}
	if err := CheckPaths(otherGame, g, l); err == nil {
		t.Error("another game's directory should have been rejected")
	}

	// A symbolic link inside the game's directory must not be able to point outside it.
	if err := os.MkdirAll(l.Files(g.ID), 0o755); err != nil {
		t.Fatal(err)
	}
	external := filepath.Join(t.TempDir(), "external.wad")
	if err := os.WriteFile(external, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(l.Files(g.ID), "link.wad")
	if err := os.Symlink(external, link); err != nil {
		t.Fatal(err)
	}
	if err := CheckPaths([]string{"-file", link}, g, l); err == nil {
		t.Error("a symbolic link pointing outside should have been rejected")
	}
}

func TestDetect(t *testing.T) {
	found := func(names ...string) func(string) (string, error) {
		return func(name string) (string, error) {
			if slices.Contains(names, name) {
				return "/bin/" + filepath.Base(name), nil
			}
			return "", exec.ErrNotFound
		}
	}
	noFlatpak := func(string) bool { return false }
	withFlatpak := func(id string) bool { return id == FlatpakID }

	tests := []struct {
		name        string
		configured  string
		lookPath    func(string) (string, error)
		hasFlatpak  func(string) bool
		want        []string
		wantFlatpak bool
		wantErr     string
	}{
		{"configured", "/opt/UZDoom.AppImage", found("/opt/UZDoom.AppImage", "uzdoom"), withFlatpak, []string{"/bin/UZDoom.AppImage"}, false, ""},
		{"a missing configured one does not fall back", "/opt/missing", found("uzdoom"), withFlatpak, nil, false, `"/opt/missing"`},
		{"in the PATH before flatpak", "", found("uzdoom"), withFlatpak, []string{"/bin/uzdoom"}, false, ""},
		{"flatpak", "", found(), withFlatpak, []string{"flatpak", "run", FlatpakID}, true, ""},
		{"gzdoom does not count", "", found("gzdoom"), noFlatpak, nil, false, "UZDoom not found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, err := detect(tt.configured, tt.lookPath, tt.hasFlatpak)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, expected it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(e.Command, tt.want) || e.Flatpak != tt.wantFlatpak {
				t.Errorf("detect() = %+v, want %q (flatpak %v)", e, tt.want, tt.wantFlatpak)
			}
		})
	}

	if _, err := detect("", found(), noFlatpak); !errors.Is(err, ErrNotFound) {
		t.Errorf("error = %v, want ErrNotFound", err)
	}
}

func TestQuote(t *testing.T) {
	got := Quote([]string{"uzdoom", "-iwad", "/a b/doom2.wad", "it's", "", "+map", "MAP01"})
	want := `uzdoom -iwad '/a b/doom2.wad' 'it'\''s' '' +map MAP01`
	if got != want {
		t.Errorf("Quote() = %s, want %s", got, want)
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

// The permissions are read from what flatpak prints, and the reading has more traps than it looks.
func TestSandboxReaches(t *testing.T) {
	const home = "/home/yak"
	const dir = "/home/yak/.local/share/broom"

	perms := func(fs string) string {
		return "[Context]\n  shared=ipc;network;\n  filesystems=" + fs + "\n  sockets=wayland;\n"
	}

	for _, tc := range []struct {
		what  string
		given string
		want  bool
	}{
		{"the exact directory", perms("/home/yak/.local/share/broom;"), true},
		{"written with a tilde", perms("~/.local/share/broom;"), true},
		{"a directory above it", perms("~/.local/share;"), true},
		{"the whole home", perms("home;"), true},
		{"the whole host", perms("host;"), true},
		{"explicitly read-write", perms("~/.local/share/broom:rw;"), true},
		{"allowed to be created", perms("~/.local/share/broom:create;"), true},

		{"nothing at all", perms(""), false},
		{"somebody else's directory", perms("~/.local/share/Steam;xdg-run/pipewire-0;"), false},
		// Read-only is not enough: the saves, the screenshots and the configuration are written
		// under the same directory the IWADs are read from.
		{"read-only", perms("~/.local/share/broom:ro;"), false},
		{"the home read-only", perms("home:ro;"), false},
		// A name that merely starts the same is a different directory.
		{"a longer name", perms("~/.local/share/broom-old;"), false},
		{"no filesystems line at all", "[Context]\n  shared=network;\n", false},

		// A denial beats a wider permission. "flatpak override --nofilesystem" writes one of these
		// rather than removing the line it undoes, so reading only the positive entries answers
		// the opposite of the truth.
		{"denied outright", perms("!~/.local/share/broom;"), false},
		{"granted the home but denied this", perms("home;!~/.local/share/broom;"), false},
		{"denied before being granted", perms("!/home/yak/.local/share/broom;home;"), false},
		{"a denial elsewhere changes nothing", perms("home;!~/.local/share/Steam;"), true},
	} {
		if got := sandboxReaches(tc.given, dir, home); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.what, got, tc.want)
		}
	}
}

// Outside a sandbox there is nothing to ask: the answer is yes without running anything.
func TestReachesOutsideFlatpak(t *testing.T) {
	if !(Engine{Command: []string{"/usr/bin/uzdoom"}}).Reaches("/anywhere") {
		t.Error("a plain binary sees the filesystem like any other program")
	}
}

// The command broom runs and the one it tells the user to type are the same command. They used to
// be two strings in two places, which is how a message ends up describing something else.
func TestAllowCommandMatchesTheMessage(t *testing.T) {
	const dir = "/home/user/.local/share/broom"

	argv := allowArgs(dir)
	if got, want := strings.Join(argv, " "), FlatpakShare(dir); got != want {
		t.Errorf("run %q, told to type %q", got, want)
	}
	if got := (ErrSandboxed{Dir: dir}).Error(); !strings.Contains(got, FlatpakShare(dir)) {
		t.Errorf("the error does not carry the remedy: %q", got)
	}
	// It asks for that directory and nothing wider.
	if !slices.Contains(argv, "--filesystem="+dir) {
		t.Errorf("argv = %v", argv)
	}
	if !slices.Contains(argv, "--user") {
		t.Errorf("it has to be a user override, needing no root: %v", argv)
	}
}

// Where there is no sandbox there is nothing to ask for, and nothing must be run.
func TestEnsureDoesNothingOutsideFlatpak(t *testing.T) {
	var said []string
	e := Engine{Command: []string{"/usr/bin/uzdoom"}}
	if err := e.Ensure("/anywhere", func(s string) { said = append(said, s) }); err != nil {
		t.Fatal(err)
	}
	if len(said) != 0 {
		t.Errorf("it said %q about a permission it never needed", said)
	}
}

// +exec names a file of the game, so it has to come out as the path of that file. Left as it was
// written it would be looked for wherever the engine happened to be started from — which for a
// game launched from a menu entry is nowhere in particular.
func TestExecResolvesAgainstTheGamesFiles(t *testing.T) {
	l := store.Layout{Root: "/data"}
	g := catalog.Game{
		ID: "test0007",
		Files: []catalog.File{{
			URL: "https://example.com/game.zip", SHA256: strings.Repeat("a", 64),
			Load: []catalog.LoadEntry{{Path: "game.wad"}, {Path: "detail.cfg"}},
		}},
		Command: catalog.Command{{"-iwad", "game.wad"}, {"+exec", "detail.cfg"}},
	}

	args := Args(g, l)
	want := filepath.Join(l.Files(g.ID), "detail.cfg")
	if i := slices.Index(args, "+exec"); i < 0 || i+1 >= len(args) || args[i+1] != want {
		t.Errorf("+exec did not come out as the file of the game: %v", args)
	}
}
