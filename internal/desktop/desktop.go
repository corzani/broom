// Package desktop creates the menu entries of installed games: the .desktop files that make a
// game show up among the system's applications.
//
// The entry does not duplicate the launching logic: it runs `broom play ID`, which is already the
// command that knows how to check the installation and the IWAD, write the log and return sensible
// exit codes. That way a game started from the menu behaves exactly like one started from the TUI,
// and fixing the launch in one place fixes it in both.
//
// The engine path deliberately does not end up in the file: it is detected at every start,
// otherwise changing UZDoom installation would mean rewriting every menu entry.
package desktop

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"broom/internal/catalog"
)

// Dir is the user's menu entry directory. It follows the same rule as store.DataDir: XDG_DATA_HOME
// when it is an absolute path, otherwise ~/.local/share, because the XDG specification requires a
// relative value to be ignored.
func Dir() (string, error) {
	if dir := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "applications"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "applications"), nil
}

// FileName is a game's file name. The prefix is there to tell broom's entries from the others and
// to avoid colliding with real applications.
func FileName(id string) string { return "broom-" + id + ".desktop" }

// Path is a game's .desktop file inside dir.
func Path(dir, id string) string { return filepath.Join(dir, FileName(id)) }

// Options says how to build the launch line.
type Options struct {
	// Broom is the path of the executable. When empty the running one is used: a menu entry must
	// point at an absolute path, because the menu does not have the terminal's PATH.
	Broom string
	// Catalog is the catalogue directory the game comes from. It has to be recorded in the entry,
	// or a game living in a non-default catalogue would not be found from the menu.
	// It is made absolute: a menu entry starts from an arbitrary working directory, so a relative
	// `--catalog catalog`, which works from the terminal, would not resolve on click.
	Catalog string
	// Dir is the menu entry directory. When empty the user's own is used.
	Dir string
}

// complete fills in the fields that were left empty.
func (o Options) complete() (Options, error) {
	if o.Broom == "" {
		exe, err := os.Executable()
		if err != nil {
			return o, fmt.Errorf("cannot find the broom executable: %w", err)
		}
		o.Broom = exe
	}
	if !filepath.IsAbs(o.Broom) {
		abs, err := filepath.Abs(o.Broom)
		if err != nil {
			return o, err
		}
		o.Broom = abs
	}
	// Same reason as the broom path: whoever launches from the menu does not have the working
	// directory the command was given from, so every recorded path must be absolute.
	if o.Catalog != "" && !filepath.IsAbs(o.Catalog) {
		abs, err := filepath.Abs(o.Catalog)
		if err != nil {
			return o, err
		}
		o.Catalog = abs
	}
	if o.Dir == "" {
		dir, err := Dir()
		if err != nil {
			return o, err
		}
		o.Dir = dir
	}
	return o, nil
}

// Write creates or rewrites the game's menu entry and returns the path of the file. Rewriting is
// intended: if the game changes name in the YAML, or broom moves, the entry is redone.
func Write(g catalog.Game, opts Options) (string, error) {
	opts, err := opts.complete()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(opts.Dir, 0o755); err != nil {
		return "", err
	}

	dst := Path(opts.Dir, g.ID)
	// Written alongside and then renamed: a half-written .desktop file would show up in the menu
	// as a broken entry.
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, []byte(content(g, opts)), 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return dst, nil
}

// Remove deletes the game's menu entry. Its not being there is not an error: the wanted outcome is
// "it does not exist", and that is where we are.
func Remove(id string, opts Options) error {
	opts, err := opts.complete()
	if err != nil {
		return err
	}
	if err := os.Remove(Path(opts.Dir, id)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Exists says whether the game already has its menu entry.
func Exists(id string, opts Options) bool {
	opts, err := opts.complete()
	if err != nil {
		return false
	}
	_, err = os.Stat(Path(opts.Dir, id))
	return err == nil
}

// Refresh updates the applications cache, if the tool is there. It is a bonus: without it the
// entry shows up anyway, at worst after a few seconds or at the next login. That is why a failure
// here is not a failure of the operation.
func Refresh(opts Options) {
	opts, err := opts.complete()
	if err != nil {
		return
	}
	exe, err := exec.LookPath("update-desktop-database")
	if err != nil {
		return
	}
	_ = exec.Command(exe, opts.Dir).Run()
}

// content builds the file.
func content(g catalog.Game, opts Options) string {
	argv := []string{opts.Broom, "play"}
	if opts.Catalog != "" {
		argv = append(argv, "--catalog", opts.Catalog)
	}
	argv = append(argv, g.ID)

	lines := []string{
		"[Desktop Entry]",
		"Type=Application",
		"Version=1.0",
		"Name=" + value(g.Name),
		"Comment=" + value(comment(g)),
		"Exec=" + execLine(argv),
		// No per-game icon: the YAML has no icon field, and pointing at a made-up path would give
		// an entry with no icon instead of one with the generic game icon.
		"Icon=applications-games",
		"Terminal=false",
		"Categories=Game;",
		"Keywords=doom;uzdoom;broom;",
		"StartupNotify=false",
		// A key of ours, with the X- prefix the specification requires for non-standard ones:
		// it is there to recognise broom's entries and trace them back to the game.
		"X-Broom-Id=" + value(g.ID),
	}
	return strings.Join(lines, "\n") + "\n"
}

// comment is the description line shown in the menu.
func comment(g catalog.Game) string {
	desc := strings.TrimSpace(g.Description)
	if i := strings.IndexByte(desc, '\n'); i >= 0 {
		desc = desc[:i]
	}
	switch {
	case desc != "" && g.Author != "":
		return desc + " (" + g.Author + ")"
	case desc != "":
		return desc
	case g.Author != "":
		return g.Author
	}
	return "A game for UZDoom"
}

// value prepares a string to be used as a field value. In the specification a backslash introduces
// escape sequences, so a real one has to be doubled; newlines and tabs would break the format,
// which is one line per field.
func value(s string) string {
	r := strings.NewReplacer(
		`\`, `\\`,
		"\n", " ",
		"\r", " ",
		"\t", " ",
	)
	return r.Replace(s)
}

// execLine builds the value of Exec out of a list of arguments.
//
// Two levels of escaping overlap here, and this is the place where it is easy to get it wrong:
// the reader first unescapes the value as a string (so `\\` becomes `\`) and only then interprets
// the quotes. So the quoting is done first, with a single backslash, and at the very end every
// backslash produced is doubled.
func execLine(argv []string) string {
	quoted := make([]string, 0, len(argv))
	for _, a := range argv {
		quoted = append(quoted, quoteArg(a))
	}
	return strings.ReplaceAll(strings.Join(quoted, " "), `\`, `\\`)
}

// reserved are the characters that force an argument to be quoted, according to the specification.
const reserved = " \t\n\"'\\><~|&;$*?#()`"

// quoteArg wraps the argument in double quotes when needed, protecting the characters that keep a
// meaning of their own inside the quotes.
func quoteArg(a string) string {
	if a == "" {
		return `""`
	}
	if !strings.ContainsAny(a, reserved) {
		return a
	}
	inside := strings.NewReplacer(
		`\`, `\\`,
		`"`, `\"`,
		"`", "\\`",
		`$`, `\$`,
	).Replace(a)
	return `"` + inside + `"`
}
