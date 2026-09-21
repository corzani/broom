package desktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"broom/internal/catalog"
)

func game() catalog.Game {
	return catalog.Game{
		ID:          "95476e7ba557",
		Name:        "Freedoom Phase 1",
		Author:      "The Freedoom Project",
		Description: "Free game compatible with Doom.\nSecond line, which must not end up in the menu.",
	}
}

// fields reads the .desktop file as a key/value map, which is how the system will read it.
func fields(t *testing.T, path string) map[string]string {
	t.Helper()

	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		if line == "" || strings.HasPrefix(line, "[") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			t.Fatalf("line without '=': %q", line)
		}
		out[k] = v
	}
	return out
}

func TestWriteMenuEntry(t *testing.T) {
	dir := t.TempDir()
	path, err := Write(game(), Options{Broom: "/usr/local/bin/broom", Catalog: "/etc/broom/catalog", Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if got := filepath.Base(path); got != "broom-95476e7ba557.desktop" {
		t.Errorf("file name = %q", got)
	}

	f := fields(t, path)
	cases := map[string]string{
		"Type":       "Application",
		"Name":       "Freedoom Phase 1",
		"Terminal":   "false",
		"Categories": "Game;",
		"X-Broom-Id": "95476e7ba557",
		// The entry does not redo the launching on its own: it calls the command that already
		// knows how.
		"Exec": "/usr/local/bin/broom play --catalog /etc/broom/catalog 95476e7ba557",
	}
	for k, want := range cases {
		if f[k] != want {
			t.Errorf("%s = %q, want %q", k, f[k], want)
		}
	}

	// The comment takes the first line only: the menu shows a single line, and a newline would
	// break the file format.
	if strings.Contains(f["Comment"], "Second line") {
		t.Errorf("Comment = %q: it should have stopped at the first line", f["Comment"])
	}
	if !strings.Contains(f["Comment"], "The Freedoom Project") {
		t.Errorf("Comment = %q: the author is missing", f["Comment"])
	}
}

// With no catalogue given, no empty --catalog is written, which would be a usage error.
func TestNoCatalogMeansNoFlag(t *testing.T) {
	dir := t.TempDir()
	path, err := Write(game(), Options{Broom: "/usr/bin/broom", Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if got := fields(t, path)["Exec"]; got != "/usr/bin/broom play 95476e7ba557" {
		t.Errorf("Exec = %q", got)
	}
}

// A menu entry starts from an arbitrary working directory, so every recorded path must be
// absolute. With a relative `--catalog catalog` — which works perfectly well from the terminal —
// the game would not be found on click: it actually happened to the first entry generated.
func TestRelativePathsBecomeAbsolute(t *testing.T) {
	dir := t.TempDir()
	path, err := Write(game(), Options{Broom: "bin/broom", Catalog: "catalog", Dir: dir})
	if err != nil {
		t.Fatal(err)
	}

	broom, err := filepath.Abs("bin/broom")
	if err != nil {
		t.Fatal(err)
	}
	cat, err := filepath.Abs("catalog")
	if err != nil {
		t.Fatal(err)
	}

	want := broom + " play --catalog " + cat + " 95476e7ba557"
	if got := fields(t, path)["Exec"]; got != want {
		t.Errorf("Exec = %q,\n   want %q", got, want)
	}
}

// Paths with spaces are the normal case on a desktop, not an exception: without quoting, the menu
// tries to launch an executable that does not exist.
func TestPathsWithSpaces(t *testing.T) {
	dir := t.TempDir()
	path, err := Write(game(), Options{
		Broom:   "/home/yak/my programs/broom",
		Catalog: "/home/yak/doom stuff/catalog",
		Dir:     dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `"/home/yak/my programs/broom" play --catalog "/home/yak/doom stuff/catalog" 95476e7ba557`
	if got := fields(t, path)["Exec"]; got != want {
		t.Errorf("Exec = %q,\n   want %q", got, want)
	}
}

// The double escaping: the value is first unescaped as a string and only then interpreted with the
// quoting rules, so a real backslash in the path has to be doubled.
func TestDoubleEscaping(t *testing.T) {
	cases := []struct {
		name string
		argv []string
		want string
	}{
		{"nothing to quote", []string{"/usr/bin/broom", "play", "abc"}, "/usr/bin/broom play abc"},
		{"space", []string{"/opt/my stuff/broom"}, `"/opt/my stuff/broom"`},
		{"backslash in the path", []string{`/opt/a\b`}, `"/opt/a\\\\b"`},
		{"quotes", []string{`/opt/a"b`}, `"/opt/a\\"b"`},
		{"dollar, which must not be expanded", []string{`/opt/$HOME`}, `"/opt/\\$HOME"`},
		{"empty argument", []string{""}, `""`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := execLine(c.argv); got != c.want {
				t.Errorf("execLine(%q) = %q, want %q", c.argv, got, c.want)
			}
		})
	}
}

func TestRemoveAndExists(t *testing.T) {
	dir := t.TempDir()
	g := game()
	opts := Options{Broom: "/usr/bin/broom", Dir: dir}

	if Exists(g.ID, opts) {
		t.Fatal("nothing should have existed")
	}
	if _, err := Write(g, opts); err != nil {
		t.Fatal(err)
	}
	if !Exists(g.ID, opts) {
		t.Fatal("after Write the entry should be there")
	}
	if err := Remove(g.ID, opts); err != nil {
		t.Fatal(err)
	}
	if Exists(g.ID, opts) {
		t.Error("after Remove the entry should be gone")
	}
	// Removing what is not there is not an error: the wanted outcome is already the case.
	if err := Remove(g.ID, opts); err != nil {
		t.Errorf("second removal: %v", err)
	}
}

// We are not the ones judging a .desktop file: if the system has the official tool, it is the tool
// that says whether the file is valid.
func TestSystemValidator(t *testing.T) {
	exe, err := exec.LookPath("desktop-file-validate")
	if err != nil {
		t.Skip("desktop-file-validate is not installed")
	}

	dir := t.TempDir()
	for _, c := range []struct {
		name string
		g    catalog.Game
		o    Options
	}{
		{"ordinary", game(), Options{Broom: "/usr/bin/broom", Catalog: "/etc/broom/catalog", Dir: dir}},
		{"paths with spaces", game(), Options{Broom: "/opt/my stuff/broom", Dir: dir}},
		{"no author, no description", catalog.Game{ID: "0f61d24aa7ca", Name: "Nothing At All"}, Options{Broom: "/usr/bin/broom", Dir: dir}},
	} {
		t.Run(c.name, func(t *testing.T) {
			path, err := Write(c.g, c.o)
			if err != nil {
				t.Fatal(err)
			}
			out, err := exec.Command(exe, path).CombinedOutput()
			if err != nil {
				b, _ := os.ReadFile(path)
				t.Errorf("desktop-file-validate rejects the file: %v\n%s\n--- file ---\n%s", err, out, b)
			}
		})
	}
}

// Dir must follow the XDG rule: a relative variable is ignored, not used.
func TestDirFollowsXDG(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "/tmp/data")
	if got, err := Dir(); err != nil || got != "/tmp/data/applications" {
		t.Errorf("with an absolute XDG: %q, %v", got, err)
	}

	t.Setenv("XDG_DATA_HOME", "relative/not/valid")
	got, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "relative") {
		t.Errorf("a relative XDG_DATA_HOME must be ignored: %q", got)
	}
	if !strings.HasSuffix(got, filepath.Join(".local", "share", "applications")) {
		t.Errorf("fallback = %q", got)
	}
}
