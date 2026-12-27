package catalog

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func validGame() Game {
	return Game{
		ID:   "3b8e1f6a90c2",
		Name: "Test",
		IWAD: "doom2",
		Files: []File{
			{URL: "https://example.org/mod.zip", SHA256: strings.Repeat("a", 64), Load: entries("mod.wad")},
			{URL: "https://example.org/fix.deh", SHA256: strings.Repeat("b", 64)},
		},
		Launch: Launch{Skill: 4, Map: "MAP01", Args: []string{"-noautoload"}},
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name   string
		modify func(*Game)
		want   string // substring expected in the error; "" when the game is valid
	}{
		{"valid", func(*Game) {}, ""},
		{"empty launch", func(g *Game) { g.Launch = Launch{} }, ""},
		{"missing id", func(g *Game) { g.ID = "" }, "id: required"},
		{"id with uppercase", func(g *Game) { g.ID = "3B8E1F6A90C2" }, `id "3B8E1F6A90C2"`},
		{"handwritten id", func(g *Game) { g.ID = "sunlust" }, `id "sunlust"`},
		{"short id", func(g *Game) { g.ID = "3b8e1f" }, `id "3b8e1f"`},
		{"missing name", func(g *Game) { g.Name = " " }, "name: required"},
		{"missing iwad", func(g *Game) { g.IWAD = "" }, "iwad: required"},
		{"unknown iwad", func(g *Game) { g.IWAD = "quake" }, `iwad "quake"`},
		{"iwad and iwad_file together", func(g *Game) { g.IWADFile = "mod.wad" }, "use only one"},
		{"valid iwad_file", func(g *Game) { g.IWAD, g.IWADFile = "", "MOD.WAD" }, ""},
		{"iwad_file not loaded", func(g *Game) { g.IWAD, g.IWADFile = "", "other.wad" }, "one of the game's files"},
		{"iwad_file with a path that does not exist", func(g *Game) { g.IWAD, g.IWADFile = "", "sub/mod.wad" }, "one of the game's files"},
		{"iwad_file that is a patch", func(g *Game) { g.IWAD, g.IWADFile = "", "fix.deh" }, "must be a .wad"},
		{"no files with a standard iwad", func(g *Game) { g.Files = nil; g.Launch = Launch{} }, ""},
		{"no files but iwad_file", func(g *Game) { g.Files, g.IWAD, g.IWADFile = nil, "", "mod.wad" }, "has no IWAD of its own"},
		{"missing url", func(g *Game) { g.Files[1].URL = "" }, "files[1]: url: required"},
		{"absolute file url", func(g *Game) { g.Files[1].URL = "file:///home/user/fix.deh" }, ""},
		{"relative file url", func(g *Game) { g.Files[1].URL = "file://fix.deh" }, "absolute path"},
		{"non-http url", func(g *Game) { g.Files[1].URL = "ftp://example.org/fix.deh" }, "must be a full"},
		{"relative url", func(g *Game) { g.Files[1].URL = "fix.deh" }, "must be a full"},
		{"missing sha256", func(g *Game) { g.Files[0].SHA256 = "" }, "files[0]: sha256: required"},
		{"short sha256", func(g *Game) { g.Files[0].SHA256 = "abc" }, "files[0]: sha256: 64 lowercase"},
		{"uppercase sha256", func(g *Game) { g.Files[0].SHA256 = strings.Repeat("A", 64) }, "files[0]: sha256: 64 lowercase"},
		{"zip with no load", func(g *Game) { g.Files[0].Load = nil }, "files[0]: load: required"},
		{"load on a file that is not an archive", func(g *Game) { g.Files[1].Load = entries("fix.deh") }, "files[1]: load: not allowed"},
		{"7z not supported", func(g *Game) { g.Files[0].URL = "https://example.org/mod.7z" }, "not supported"},
		// The size is optional, because the catalogue predates it. A negative one is a mistake and
		// not an omission: it would be shown as a download that costs nothing.
		{"no size at all", func(g *Game) { g.Files[0].Size = 0 }, ""},
		{"a real size", func(g *Game) { g.Files[0].Size = 44161687 }, ""},
		{"a negative size", func(g *Game) { g.Files[0].Size = -1 }, "size: a number of bytes"},
		{"url with no extension", func(g *Game) { g.Files[1].URL = "https://example.org/download?id=3" }, "not supported"},
		// A URL that ends in an identifier instead of the file — a mirror, a redirect — is what
		// name: is there for: it says what was downloaded when the address does not.
		{"url with no extension, named", func(g *Game) {
			g.Files[1].URL, g.Files[1].FileName = "https://example.org/mirror/55de78ea", "fix.deh"
		}, ""},
		{"named as an archive", func(g *Game) {
			g.Files[1].URL, g.Files[1].FileName, g.Files[1].Load = "https://example.org/mirror/55de78ea", "mod.zip", entries("extra.wad")
		}, ""},
		{"the name wins over the url", func(g *Game) { g.Files[1].FileName = "fix.7z" }, "name: the kind"},
		{"name with a directory", func(g *Game) { g.Files[1].FileName = "sub/fix.deh" }, "name: \"sub/fix.deh\""},
		{"name that climbs out", func(g *Game) { g.Files[1].FileName = "../fix.deh" }, "name: \"../fix.deh\""},
		{"name with a backslash", func(g *Game) { g.Files[1].FileName = `sub\fix.deh` }, "name: "},
		{"name made of spaces", func(g *Game) { g.Files[1].FileName = "  " }, "name: a file name is needed"},
		{"name with control characters", func(g *Game) { g.Files[1].FileName = "fix\n.deh" }, "control characters"},
		{"the message says how to fix an unnamed url", func(g *Game) {
			g.Files[1].URL = "https://example.org/mirror/55de78ea"
		}, "say what it is with name:"},
		{"zip slip", func(g *Game) { g.Files[0].Load = entries("maps/../../evil.wad") }, "inside the archive"},
		{"absolute path", func(g *Game) { g.Files[0].Load = entries("/etc/evil.wad") }, "inside the archive"},
		{"backslash", func(g *Game) { g.Files[0].Load = entries(`maps\mod.wad`) }, "separator"},
		{"load that cannot be loaded", func(g *Game) { g.Files[0].Load = entries("readme.txt") }, "cannot be loaded"},
		{"nested zip in load", func(g *Game) { g.Files[0].Load = entries("inner.zip") }, "cannot be loaded"},
		{"duplicate names", func(g *Game) { g.Files[1].URL = "https://example.org/sub/MOD.WAD" }, "already installed"},
		{"engine file in an archive", func(g *Game) { g.Files[0].Load = entries("Resources/gzdoom.pk3") }, "engine file"},
		{"engine file directly", func(g *Game) { g.Files[1].URL = "file:///games/Resources/Lights.pk3" }, "engine file"},
		{"configuration without command", func(g *Game) { g.Files[1].URL = "https://example.org/game.ini" }, "only with command"},
		{"skill out of range", func(g *Game) { g.Launch.Skill = 6 }, "launch.skill 6"},
		{"negative skill", func(g *Game) { g.Launch.Skill = -1 }, "launch.skill -1"},
		{"map with spaces", func(g *Game) { g.Launch.Map = "MAP 01" }, "launch.map"},
		{"managed arg", func(g *Game) { g.Launch.Args = []string{"-IWAD"} }, "managed by broom"},
		{"empty arg", func(g *Game) { g.Launch.Args = []string{" "} }, "empty argument"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := validGame()
			tt.modify(&g)
			err := g.Validate()
			if tt.want == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, expected it to contain %q", err, tt.want)
			}
		})
	}
}

func TestValidateReportsAllProblems(t *testing.T) {
	err := Game{}.Validate()
	if err == nil {
		t.Fatal("an error was expected")
	}
	for _, want := range []string{"id: required", "name: required", "iwad: required"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, %q is missing", err, want)
		}
	}
}

func TestInstalledFiles(t *testing.T) {
	g := validGame()
	g.Files[0].Load = entries("sub/mod.wad", "sub/extra.pk3")
	g.Files[0].Dir = "mega"
	want := []Installed{{"mega/mod.wad", KindResource}, {"mega/extra.pk3", KindResource}, {"fix.deh", KindDeh}}
	if got := g.InstalledFiles(); !slices.Equal(got, want) {
		t.Errorf("InstalledFiles() = %v, want %v", got, want)
	}
}

// magnetURI is a valid magnet for the tests: the infohash does not have to exist for real.
const magnetURI = "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=Package"

// torrentGame is a game that picks two files out of a single torrent, each with its own hash.
func torrentGame() Game {
	return Game{
		ID: "7c1d4e9f02ab", Name: "From torrent", IWAD: "doom2",
		Files: []File{{
			URL: magnetURI,
			Load: []LoadEntry{
				{Path: "Package/one.pk3", SHA256: strings.Repeat("a", 64)},
				{Path: "Package/two.wad", SHA256: strings.Repeat("b", 64)},
			},
		}},
	}
}

func TestValidateTorrent(t *testing.T) {
	tests := []struct {
		name   string
		modify func(*Game)
		want   string // substring expected in the error; "" when the game is valid
	}{
		{"valid", func(*Game) {}, ""},
		{"a single file out of the torrent", func(g *Game) { g.Files[0].Load = g.Files[0].Load[:1] }, ""},
		{"with a dir of its own", func(g *Game) { g.Files[0].Dir = "package" }, ""},
		{"several sources, same torrent", func(g *Game) {
			// Two entries picking from the same magnet: the case of the single, huge torrent.
			g.Files = append(g.Files, File{
				URL:  magnetURI,
				Dir:  "extra",
				Load: []LoadEntry{{Path: "Package/three.wad", SHA256: strings.Repeat("c", 64)}},
			})
		}, ""},
		{"no hash on the entry", func(g *Game) { g.Files[0].Load[1].SHA256 = "" }, "required for torrents"},
		{"malformed entry hash", func(g *Game) { g.Files[0].Load[0].SHA256 = "abc" }, "64 lowercase hexadecimal"},
		{"sha256 on the source", func(g *Game) { g.Files[0].SHA256 = strings.Repeat("d", 64) }, "has no single archive"},
		{"no load", func(g *Game) { g.Files[0].Load = nil }, "which files to take from the torrent"},
		{"missing xt", func(g *Game) { g.Files[0].URL = "magnet:?dn=Package" }, "urn:btih"},
		{"path that escapes", func(g *Game) { g.Files[0].Load[0].Path = "../outside.pk3" }, "inside the archive"},
		{"engine file", func(g *Game) { g.Files[0].Load[0].Path = "Package/gzdoom.pk3" }, "engine file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := torrentGame()
			tt.modify(&g)
			err := g.Validate()
			if tt.want == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, expected it to contain %q", err, tt.want)
			}
		})
	}
}

func TestParseLoad(t *testing.T) {
	input := `
id: 7c1d4e9f02ab
name: From torrent
iwad: doom2
files:
  - url: "` + magnetURI + `"
    load:
      - path: Package/one.pk3
        sha256: "` + strings.Repeat("a", 64) + `"
  - url: https://example.org/mod.zip
    sha256: "` + strings.Repeat("b", 64) + `"
    load: [plain.wad]
`
	g, err := Parse(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	if err := g.Validate(); err != nil {
		t.Fatal(err)
	}

	// The mapping form carries its hash, the string form does not.
	if v := g.Files[0].Load[0]; v.Path != "Package/one.pk3" || v.SHA256 != strings.Repeat("a", 64) {
		t.Errorf("entry with hash = %+v", v)
	}
	if v := g.Files[1].Load[0]; v.Path != "plain.wad" || v.SHA256 != "" {
		t.Errorf("plain entry = %+v", v)
	}
	if !g.Files[0].IsTorrent() || g.Files[1].IsTorrent() {
		t.Error("IsTorrent does not tell the two sources apart")
	}

	// Unknown keys inside an entry do not pass in silence.
	broken := strings.Replace(input, "        sha256:", "        hash:", 1)
	if _, err := Parse(strings.NewReader(broken)); err == nil || !strings.Contains(err.Error(), "hash") {
		t.Errorf("error = %v, expected the unknown key to be rejected", err)
	}
}

func TestValidateDir(t *testing.T) {
	tests := []struct {
		name   string
		modify func(*Game)
		want   string // substring expected in the error; "" when the game is valid
	}{
		{"plain dir", func(g *Game) { g.Files[0].Dir = "mega" }, ""},
		{"nested dir", func(g *Game) { g.Files[0].Dir = "package/mega" }, ""},
		{"absolute dir", func(g *Game) { g.Files[0].Dir = "/etc" }, "relative path"},
		{"dir that escapes", func(g *Game) { g.Files[0].Dir = "../../other" }, "stay inside files/"},
		{"dir with a backslash", func(g *Game) { g.Files[0].Dir = `mega\sub` }, "separator"},
		{"dir with control characters", func(g *Game) { g.Files[0].Dir = "mega\nsub" }, "control characters"},
		{"same path twice", func(g *Game) {
			g.Files[0].Load = entries("a/mod.wad", "b/mod.wad")
			g.Files[0].Dir = "mega"
		}, "already installed"},
		{"same name in different directories", func(g *Game) {
			g.Files[1].URL = "https://example.org/other/mod.wad"
			g.Files[1].Dir = "second"
		}, "-allowduplicates is needed"},
		{"iwad_file with a dir", func(g *Game) {
			g.IWAD, g.IWADFile = "", "mega/mod.wad"
			g.Files[0].Dir = "mega"
		}, ""},
		{"iwad_file without the dir when it is needed", func(g *Game) {
			g.IWAD, g.IWADFile = "", "mod.wad"
			g.Files[0].Dir = "mega"
		}, "relative to files/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := validGame()
			tt.modify(&g)
			err := g.Validate()
			if tt.want == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, expected it to contain %q", err, tt.want)
			}
		})
	}
}

func TestSameNamesWithAllowDuplicates(t *testing.T) {
	g := commandGame()
	g.Files = append(g.Files, File{URL: "file:///p/other/game.pk3", SHA256: strings.Repeat("d", 64), Dir: "second"})
	g.Command = Command{
		{"-iwad", "freedoom2"},
		{"-config", "game.ini"},
		{"-file", "menu.pk3", "game.pk3", "second/game.pk3"},
	}
	if err := g.Validate(); err == nil || !strings.Contains(err.Error(), "-allowduplicates") {
		t.Fatalf("error = %v, expected -allowduplicates to be suggested", err)
	}

	g.Command = append(g.Command, []string{"-allowduplicates"})
	if err := g.Validate(); err != nil {
		t.Errorf("with -allowduplicates it should have passed: %v", err)
	}
}

// commandGame is a game in explicit form: three files and a command line that uses them all.
func commandGame() Game {
	return Game{
		ID:   "a5817a10bfea",
		Name: "Explicit",
		Files: []File{
			{URL: "file:///p/menu.pk3", SHA256: strings.Repeat("a", 64)},
			{URL: "file:///p/game.pk3", SHA256: strings.Repeat("b", 64)},
			{URL: "file:///p/game.ini", SHA256: strings.Repeat("c", 64)},
		},
		Command: Command{
			{"-iwad", "freedoom2"},
			{"-config", "game.ini"},
			{"-file", "menu.pk3", "game.pk3"},
		},
	}
}

func TestValidateCommand(t *testing.T) {
	tests := []struct {
		name   string
		modify func(*Game)
		want   string // substring expected in the error; "" when the game is valid
	}{
		{"valid", func(*Game) {}, ""},
		{"option with no values", func(g *Game) { g.Command = append(g.Command, []string{"-noautoload"}) }, ""},
		{"cvar", func(g *Game) { g.Command = append(g.Command, []string{"+set", "compatmode", "2"}) }, ""},
		{"the game's own IWAD", func(g *Game) {
			g.Command = Command{{"-iwad", "game.pk3"}, {"-config", "game.ini"}, {"-file", "menu.pk3"}}
		}, ""},
		{"together with iwad", func(g *Game) { g.IWAD = "doom2" }, "cannot be used together with iwad"},
		{"together with iwad_file", func(g *Game) { g.IWADFile = "game.pk3" }, "cannot be used together with iwad"},
		{"together with launch", func(g *Game) { g.Launch = Launch{Skill: 3} }, "cannot be used together with launch"},
		{"without -iwad", func(g *Game) { g.Command = g.Command[1:] }, "exactly one -iwad entry"},
		{"two -iwad", func(g *Game) { g.Command = append(g.Command, []string{"-iwad", "doom2"}) }, "found 2"},
		{"-iwad with two values", func(g *Game) { g.Command[0] = []string{"-iwad", "doom2", "doom.wad"} }, "a single value"},
		{"unknown -iwad", func(g *Game) { g.Command[0] = []string{"-iwad", "quake"} }, "is not a standard IWAD"},
		{"-iwad on a patch", func(g *Game) { g.Command[0] = []string{"-iwad", "game.ini"} }, "cannot act as an IWAD"},
		{"file that does not exist", func(g *Game) { g.Command[2] = []string{"-file", "missing.pk3"} }, "is not among the game's files"},
		{"-file on a configuration", func(g *Game) {
			g.Command[1] = []string{"-file", "game.ini"}
			g.Command[2] = []string{"-file", "menu.pk3", "game.pk3"}
		}, "-file does not accept"},
		{"-config on a pk3", func(g *Game) { g.Command[1] = []string{"-config", "menu.pk3"} }, "-config does not accept"},
		{"-config with two files", func(g *Game) { g.Command[1] = []string{"-config", "game.ini", "menu.pk3"} }, "a single file"},
		{"-config with no file", func(g *Game) { g.Command[1] = []string{"-config"} }, "wants at least one file"},
		{"file used twice", func(g *Game) { g.Command[2] = []string{"-file", "menu.pk3", "menu.pk3", "game.pk3"} }, "used more than once"},
		{"file not used", func(g *Game) { g.Command[2] = []string{"-file", "menu.pk3"} }, `"game.pk3" is not used`},
		{"option managed by broom", func(g *Game) { g.Command = append(g.Command, []string{"-savedir", "/tmp"}) }, "is managed by broom"},
		{"entry with no option", func(g *Game) { g.Command = append(g.Command, []string{"menu.pk3"}) }, "is not an option"},
		{"empty entry", func(g *Game) { g.Command = append(g.Command, nil) }, "empty entry"},
		{"negative number", func(g *Game) { g.Command = append(g.Command, []string{"+set", "gravity", "-1.5"}) }, ""},
	}
	for name, group := range map[string][]string{
		"-file in capitals":         {"-FILE", "menu.pk3"},
		"+exec in capitals":         {"+EXEC", "game.ini"},
		"relative path":             {"+set", "x", "../../outside"},
		"absolute path":             {"+set", "x", "/etc/passwd"},
		"home path":                 {"+set", "x", "~"},
		"windows path":              {"+set", "x", `..\outside`},
		"file as a plain value":     {"-skill", "outside.wad"},
		"option as a value":         {"-skill", "-file"},
		"log written elsewhere":     {"+logfile", "outside.txt"},
		"log in capitals":           {"+LogFile", "outside.txt"},
		"demo recorded elsewhere":   {"-record", "outside"},
		"second console command":    {"+set", "x", "1;logfile outside"},
		"command inside the option": {"+logfile outside.txt"},
	} {
		tests = append(tests, struct {
			name   string
			modify func(*Game)
			want   string
		}{name, func(g *Game) { g.Command = append(g.Command, group) }, "command[3]"})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := commandGame()
			tt.modify(&g)
			err := g.Validate()
			if tt.want == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, expected it to contain %q", err, tt.want)
			}
		})
	}
}

// The short form hands its arguments to the same engine, so the same ways out are closed there.
func TestValidateLaunch(t *testing.T) {
	valid := []Launch{
		{Args: []string{"-noautoload", "+set", "gravity", "-1", "-nomonsters"}},
		{Map: "E1M1"},
	}
	for _, l := range valid {
		g := validGame()
		g.Launch = l
		if err := g.Validate(); err != nil {
			t.Errorf("%+v: unexpected error: %v", l, err)
		}
	}

	refused := []Launch{
		{Args: []string{"+logfile", "outside.txt"}},
		{Args: []string{"+exec", "outside.cfg"}},
		{Args: []string{"+EXEC", "outside"}},
		{Args: []string{"-exec", "outside"}},
		{Args: []string{"-noautoload", "../../outside.wad"}},
		{Args: []string{"outside.wad"}},
		{Args: []string{"+set x"}},
		{Args: []string{"+set", "x", "1;quit"}},
		{Map: "MAP01;quit"},
		{Map: "../MAP01"},
	}
	for _, l := range refused {
		g := validGame()
		g.Launch = l
		if err := g.Validate(); err == nil || !strings.Contains(err.Error(), "launch.") {
			t.Errorf("%+v: error = %v, expected it to be refused", l, err)
		}
	}
}

func TestIWADKey(t *testing.T) {
	tests := []struct {
		name string
		game Game
		want string
	}{
		{"short form", Game{IWAD: "doom2"}, "doom2"},
		{"game that is the IWAD", Game{IWADFile: "square1.pk3"}, ""},
		{"command with a standard IWAD", Game{Command: Command{{"-file", "mod.pk3"}, {"-iwad", "freedoom2"}}}, "freedoom2"},
		{"command with the game's own IWAD", Game{Command: Command{{"-iwad", "base.pk3"}}}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.game.IWADKey(); got != tt.want {
				t.Errorf("IWADKey() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNewID(t *testing.T) {
	seen := map[string]bool{}
	for range 100 {
		id := NewID()
		if !idRe.MatchString(id) {
			t.Fatalf("id %q does not match the format", id)
		}
		if seen[id] {
			t.Fatalf("id %q generated twice", id)
		}
		seen[id] = true
	}
}

func TestParse(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string // substring expected in the error; "" when valid
	}{
		{"valid", "id: x\nname: X\n", ""},
		{"unknown field", "id: x\nwrongfield: X\n", "wrongfield"},
		{"empty file", "", "empty file"},
		{"two documents", "id: x\n---\nid: y\n", "a single YAML document"},
		{"broken yaml", "id: [x\n", "yaml"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(strings.NewReader(tt.input))
			if tt.want == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, expected it to contain %q", err, tt.want)
			}
		})
	}
}

func TestParseFields(t *testing.T) {
	input := `
id: cccccccccccc
name: Demo
iwad_file: demo.pk3
files:
  - url: https://example.org/demo.zip
    sha256: "` + strings.Repeat("c", 64) + `"
    load: [demo.pk3, demo.deh]
launch:
  skill: 3
  map: MAP07
  args: ["-nolights"]
`
	g, err := Parse(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	if err := g.Validate(); err != nil {
		t.Fatal(err)
	}
	if g.IWADFile != "demo.pk3" || len(g.Files) != 1 || len(g.Files[0].Load) != 2 || g.Launch.Skill != 3 || g.Launch.Map != "MAP07" {
		t.Fatalf("fields read badly: %+v", g)
	}
}

func TestParseCommand(t *testing.T) {
	input := `
id: a5817a10bfea
name: Explicit
files:
  - url: file:///p/mod.wad
    sha256: "` + strings.Repeat("e", 64) + `"
command:
  - [-iwad, doom2]
  - [-file, mod.wad]
  - [-skill, 4]
`
	g, err := Parse(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	if err := g.Validate(); err != nil {
		t.Fatal(err)
	}
	want := Command{{"-iwad", "doom2"}, {"-file", "mod.wad"}, {"-skill", "4"}}
	if len(g.Command) != len(want) {
		t.Fatalf("command = %v", g.Command)
	}
	for i := range want {
		if !slices.Equal(g.Command[i], want[i]) {
			t.Errorf("command[%d] = %q, want %q", i, g.Command[i], want[i])
		}
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	game := func(id string) string {
		return "id: " + id + "\nname: N\niwad: doom2\nfiles:\n  - url: https://example.org/a.wad\n    sha256: \"" + strings.Repeat("d", 64) + "\"\n"
	}
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("b.yaml", game("bbbbbbbbbbbb"))
	write("a.yml", game("aaaaaaaaaaaa"))
	write("c.yaml", game("bbbbbbbbbbbb")) // duplicate id
	write("d.yaml", "id: broken\n")       // not valid
	write("note.txt", "this is not yaml") // ignored
	// Directories are to be ignored even when the name ends in .yaml.
	if err := os.Mkdir(filepath.Join(dir, "sub.yaml"), 0o755); err != nil {
		t.Fatal(err)
	}

	games, problems, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	// The two games are named the same, so it is the id that settles the order.
	if len(games) != 2 || games[0].ID != "aaaaaaaaaaaa" || games[1].ID != "bbbbbbbbbbbb" {
		t.Fatalf("games = %+v", games)
	}
	if games[0].Source != filepath.Join(dir, "a.yml") {
		t.Errorf("Source = %q", games[0].Source)
	}
	if len(problems) != 2 {
		t.Fatalf("problems = %+v", problems)
	}
	if !strings.Contains(problems[0].Err.Error(), "already used") || filepath.Base(problems[0].Path) != "c.yaml" {
		t.Errorf("duplicate id problem = %+v", problems[0])
	}
	if filepath.Base(problems[1].Path) != "d.yaml" {
		t.Errorf("invalid file problem = %+v", problems[1])
	}
}

func TestSort(t *testing.T) {
	games := []Game{
		{ID: "cccccccccccc", Name: "Sunlust"},
		{ID: "aaaaaaaaaaaa", Name: "ashes: afterglow"}, // lowercase: the order does not care
		{ID: "dddddddddddd", Name: "Ashes: Hard Reset"},
		{ID: "bbbbbbbbbbbb", Name: "Ashes: Hard Reset"}, // same name: the id decides
	}
	Sort(games)

	var ids []string
	for _, g := range games {
		ids = append(ids, g.ID)
	}
	want := []string{"aaaaaaaaaaaa", "bbbbbbbbbbbb", "dddddddddddd", "cccccccccccc"}
	if !slices.Equal(ids, want) {
		t.Errorf("order = %v, want %v", ids, want)
	}
}

func TestLoadMissingDir(t *testing.T) {
	if _, _, err := Load(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("expected an error for a directory that does not exist")
	}
}

// The catalogues in the repository have to stay valid. The published one may be empty: a game is
// only in it with its author's consent.
func TestRepositoryCatalogs(t *testing.T) {
	published := filepath.Join("..", "..", "catalog")
	examples := filepath.Join(published, "examples")
	for _, dir := range []string{published, examples} {
		games, problems, err := Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range problems {
			t.Errorf("%s: %v", p.Path, p.Err)
		}
		if dir == examples && len(games) == 0 {
			t.Error("there are no examples")
		}
	}
}

// entries builds load entries with no hash of their own, like the plain strings in the YAML.
func entries(paths ...string) []LoadEntry {
	out := make([]LoadEntry, 0, len(paths))
	for _, p := range paths {
		out = append(out, LoadEntry{Path: p})
	}
	return out
}

// What an entry says it weighs, and what it says when it does not know. The number cannot be
// worked out from anything else: the sha256 pins the bytes without saying how many there are.
func TestDownload(t *testing.T) {
	const sha = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	file := func(size int64) File {
		return File{URL: "https://example.org/mod.wad", SHA256: sha, Size: size}
	}

	for _, tc := range []struct {
		what     string
		files    []File
		want     int64
		complete bool
	}{
		{"nothing to download", nil, 0, false},
		{"one file", []File{file(100)}, 100, true},
		{"two files", []File{file(100), file(23)}, 123, true},
		// A partial answer is worth having, but it must not pass for a complete one: the caller
		// shows it as "at least".
		{"one of the two says nothing", []File{file(100), file(0)}, 100, false},
		{"none of them says anything", []File{file(0), file(0)}, 0, false},
	} {
		g := Game{Files: tc.files}
		n, complete := g.Download()
		if n != tc.want || complete != tc.complete {
			t.Errorf("%s: %d, %v; want %d, %v", tc.what, n, complete, tc.want, tc.complete)
		}
	}
}

// A standalone game ships its resources as .ipk3: the same pk3 with a letter in front saying it
// needs no Doom under it. Blade of Agony is one, and an entry that named its file was refused
// because the extension was not in the list.
func TestKindOfStandalonePk3(t *testing.T) {
	for _, name := range []string{"boa.ipk3", "BOA.IPK3", "game.ipk7"} {
		if got := KindOf(name); got != KindResource {
			t.Errorf("KindOf(%q) = %v, want a resource", name, got)
		}
	}
}

// A game may carry the picture that stands for it. Blade of Agony does: it has no title picture,
// because its title screen is a playable map, and its release ships real box art instead.
func TestCoverMustBeAPictureAmongTheGamesFiles(t *testing.T) {
	g := validGame()
	g.Files = []File{{
		URL:    "https://example.com/game.zip",
		SHA256: strings.Repeat("a", 64),
		Load:   []LoadEntry{{Path: "game.wad"}, {Path: "boxart.jpg"}},
	}}
	g.Cover = "boxart.jpg"
	if err := g.Validate(); err != nil {
		t.Fatalf("a picture the game installs must be allowed as its cover: %v", err)
	}

	g.Cover = "elsewhere.jpg"
	if err := g.Validate(); err == nil || !strings.Contains(err.Error(), "not among") {
		t.Errorf("a cover the game does not install must be refused: %v", err)
	}

	g.Cover = "game.wad"
	if err := g.Validate(); err == nil || !strings.Contains(err.Error(), ".png or .jpg") {
		t.Errorf("a cover that is not a picture must be refused: %v", err)
	}
}

// And a picture is never a command-line file: it must not be demanded of the command, nor accepted
// by an option that takes files.
func TestAPictureIsNotAFileForTheEngine(t *testing.T) {
	if kindAllowed("-file", KindImage) {
		t.Error("-file must not accept a picture")
	}
	g := validGame()
	g.IWAD = ""
	g.Launch = Launch{}
	g.Files = []File{{
		URL:    "https://example.com/game.zip",
		SHA256: strings.Repeat("a", 64),
		Load:   []LoadEntry{{Path: "game.wad"}, {Path: "boxart.jpg"}},
	}}
	g.Command = Command{{"-iwad", "game.wad"}}
	g.Cover = "boxart.jpg"
	if err := g.Validate(); err != nil {
		t.Errorf("the picture must not be reported as unused by command: %v", err)
	}
}

// +exec runs a file of console commands the game ships — the settings its own launcher applies.
// It takes the same kind of file as -config and, like it, one the game actually installs.
func TestExecWantsAConfigFileOfTheGame(t *testing.T) {
	base := func() Game {
		g := validGame()
		g.IWAD, g.Launch = "", Launch{}
		g.Files = []File{{
			URL: "https://example.com/game.zip", SHA256: strings.Repeat("a", 64),
			Load: []LoadEntry{{Path: "game.wad"}, {Path: "detail.cfg"}},
		}}
		return g
	}

	g := base()
	g.Command = Command{{"-iwad", "game.wad"}, {"+exec", "detail.cfg"}}
	if err := g.Validate(); err != nil {
		t.Errorf("a config file of the game must be allowed after +exec: %v", err)
	}

	g = base()
	g.Command = Command{{"-iwad", "game.wad"}, {"+exec", "game.wad"}}
	if err := g.Validate(); err == nil || !strings.Contains(err.Error(), "does not accept") {
		t.Errorf("+exec must refuse what is not a config file: %v", err)
	}

	g = base()
	g.Command = Command{{"-iwad", "game.wad"}, {"+exec", "elsewhere.cfg"}}
	if err := g.Validate(); err == nil || !strings.Contains(err.Error(), "not among") {
		t.Errorf("+exec must refuse a file the game does not install: %v", err)
	}
}
