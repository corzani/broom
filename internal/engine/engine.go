// Package engine finds UZDoom and builds the command line that launches a game.
package engine

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"broom/internal/catalog"
	"broom/internal/store"
)

// FlatpakID is UZDoom's app id on Flathub.
const FlatpakID = "org.zdoom.UZDoom"

// ErrNotFound says that UZDoom is not installed.
var ErrNotFound = errors.New("UZDoom not found: install it from Flathub (" + FlatpakID + ") or use the official AppImage")

// Engine is the command that starts UZDoom.
type Engine struct {
	Command []string // e.g. ["/usr/bin/uzdoom"] or ["flatpak", "run", "org.zdoom.UZDoom"]
	Flatpak bool     // runs inside the Flatpak sandbox and only sees the directories it is allowed
}

// Detect finds the engine. configured is the path chosen by the user, "" when absent: when it is
// given it has to work, with no falling back to autodetection.
func Detect(configured string) (Engine, error) {
	return detect(configured, exec.LookPath, flatpakInstalled)
}

func detect(configured string, lookPath func(string) (string, error), hasFlatpak func(string) bool) (Engine, error) {
	if configured != "" {
		p, err := lookPath(configured)
		if err != nil {
			return Engine{}, fmt.Errorf("engine %q cannot be used: %w", configured, err)
		}
		return Engine{Command: []string{p}}, nil
	}
	if p, err := lookPath("uzdoom"); err == nil {
		return Engine{Command: []string{p}}, nil
	}
	if hasFlatpak(FlatpakID) {
		return Engine{Command: []string{"flatpak", "run", FlatpakID}, Flatpak: true}, nil
	}
	return Engine{}, ErrNotFound
}

func flatpakInstalled(appID string) bool {
	if _, err := exec.LookPath("flatpak"); err != nil {
		return false
	}
	return exec.Command("flatpak", "info", appID).Run() == nil
}

// Argv returns the complete command that launches g.
func (e Engine) Argv(g catalog.Game, l store.Layout) []string {
	return append(slices.Clone(e.Command), Args(g, l)...)
}

// Run starts the game and waits for it to finish. The engine's output goes into the game's log:
// the terminal stays with the TUI. Before starting it checks the paths and prepares the save and
// screenshot directories.
func (e Engine) Run(g catalog.Game, l store.Layout, log func(string)) error {
	args := Args(g, l)
	if err := CheckPaths(args, g, l); err != nil {
		return err
	}
	if err := e.Ensure(l.Root, log); err != nil {
		return err
	}
	for _, d := range []string{l.Saves(g.ID), l.Screenshots(g.ID)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	logFile, err := os.Create(l.Log(g.ID))
	if err != nil {
		return err
	}
	defer logFile.Close()

	argv := append(slices.Clone(e.Command), args...)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdout, cmd.Stderr = logFile, logFile
	return cmd.Run()
}

// Args builds the engine arguments for g, which must be a valid game. With `command` the order is
// the one written in the YAML; otherwise the fixed order applies: -iwad, -file, -deh,
// -bex, -skill, launch.args, +map. At the end broom always adds -noautoload, -savedir and -shotdir:
// the game has to be what the YAML says, without the files the user auto-loads from their own
// configuration.
func Args(g catalog.Game, l store.Layout) []string {
	var args []string
	if len(g.Command) > 0 {
		args = explicitArgs(g, l)
	} else {
		args = shortArgs(g, l)
	}
	if !slices.ContainsFunc(args, func(a string) bool { return strings.EqualFold(a, "-noautoload") }) {
		args = append(args, "-noautoload")
	}
	return append(args, "-savedir", l.Saves(g.ID), "-shotdir", l.Screenshots(g.ID))
}

// CheckPaths makes sure every absolute path in args stays inside the game's directory or is the
// shared IWAD. It is the last net: a strange YAML or a bug in broom must not be able to make the
// engine read files outside those directories. Symbolic links are resolved, so there is no getting
// out through one of them either.
func CheckPaths(args []string, g catalog.Game, l store.Layout) error {
	roots := []string{resolvePath(l.Game(g.ID)), resolvePath(l.Shared())}
	for _, a := range args {
		if !filepath.IsAbs(a) {
			continue
		}
		p := resolvePath(a)
		inside := slices.ContainsFunc(roots, func(root string) bool {
			return p == root || strings.HasPrefix(p, root+string(filepath.Separator))
		})
		if !inside {
			return fmt.Errorf("path outside the game's directories: %s", a)
		}
	}
	return nil
}

// resolvePath resolves symbolic links when the file already exists.
func resolvePath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// explicitArgs translates the `command` block, replacing the file names with the real paths.
func explicitArgs(g catalog.Game, l store.Layout) []string {
	files := l.Files(g.ID)
	var args []string

	for _, group := range g.Command {
		opt, values := group[0], group[1:]
		args = append(args, opt)
		for _, v := range values {
			switch opt {
			case "-iwad":
				if file, standard := catalog.IWADs[v]; standard {
					args = append(args, filepath.Join(l.Shared(), file))
				} else {
					args = append(args, filepath.Join(files, filepath.FromSlash(v)))
				}
			case "-config":
				// The game's configuration is copied once into games/<id>/config.ini, so that the
				// user's changes survive an update of the game.
				args = append(args, l.Config(g.ID))
			case "-file", "-deh", "-bex":
				args = append(args, filepath.Join(files, filepath.FromSlash(v)))
			default:
				args = append(args, v)
			}
		}
	}
	return args
}

// shortArgs builds the command line of the short form.
func shortArgs(g catalog.Game, l store.Layout) []string {
	files := l.Files(g.ID)
	iwad := filepath.Join(l.Shared(), catalog.IWADs[g.IWAD])

	var resources, deh, bex []string
	for _, f := range g.InstalledFiles() {
		p := filepath.Join(files, filepath.FromSlash(f.Path))
		switch {
		case g.IWADFile != "" && strings.EqualFold(f.Path, g.IWADFile):
			iwad = p
		case f.Kind == catalog.KindDeh:
			deh = append(deh, p)
		case f.Kind == catalog.KindBex:
			bex = append(bex, p)
		default:
			resources = append(resources, p)
		}
	}

	args := []string{"-iwad", iwad}
	args = appendList(args, "-file", resources)
	args = appendList(args, "-deh", deh)
	args = appendList(args, "-bex", bex)
	if g.Launch.Skill > 0 {
		args = append(args, "-skill", strconv.Itoa(g.Launch.Skill))
	}
	args = append(args, g.Launch.Args...)
	if g.Launch.Map != "" {
		args = append(args, "+map", g.Launch.Map)
	}
	return args
}

func appendList(args []string, option string, values []string) []string {
	if len(values) == 0 {
		return args
	}
	return append(append(args, option), values...)
}

// Quote formats argv as a line to paste into a POSIX shell.
func Quote(argv []string) string {
	parts := make([]string, len(argv))
	for i, a := range argv {
		parts[i] = quoteArg(a)
	}
	return strings.Join(parts, " ")
}

func quoteArg(s string) string {
	safe := func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./+=:,@%", r)
	}
	if s != "" && strings.IndexFunc(s, func(r rune) bool { return !safe(r) }) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// ErrSandboxed says the engine runs in a sandbox that cannot reach broom's directory. It carries
// the command that puts it right, because the answer is useless without it.
type ErrSandboxed struct {
	Dir string // the directory the engine cannot see
}

func (e ErrSandboxed) Error() string {
	return fmt.Sprintf("UZDoom runs in Flatpak and cannot see %s, where the games and the IWADs are. Allow it with:\n  %s", e.Dir, FlatpakShare(e.Dir))
}

// FlatpakShare is the command that gives the sandbox access to dir, as one would type it.
func FlatpakShare(dir string) string { return strings.Join(allowArgs(dir), " ") }

// allowArgs is that same command, ready to be run. The two are one function so that the message
// telling the user what to type can never drift from what broom itself runs.
func allowArgs(dir string) []string {
	return []string{"flatpak", "override", "--user", "--filesystem=" + dir, FlatpakID}
}

// Ensure makes sure the engine can reach dir, asking Flatpak for the permission when it cannot.
//
// broom grants it instead of printing the command and leaving the user to it, because the failure
// it prevents does not look like itself: the engine starts, finds no IWAD, and the blame lands on
// a download that had in fact already happened. The permission asked for is broom's own directory
// and nothing wider, it is a user override that needs no root, and `flatpak override --user
// --reset org.zdoom.UZDoom` takes it back.
//
// It is never done quietly. log is told before and after, so that a change to the user's Flatpak
// configuration is something they read rather than something they discover.
func (e Engine) Ensure(dir string, log func(string)) error {
	if e.Reaches(dir) {
		return nil
	}
	say(log, "UZDoom cannot see "+dir+": asking Flatpak for permission")

	argv := allowArgs(dir)
	if err := exec.Command(argv[0], argv[1:]...).Run(); err != nil {
		return ErrSandboxed{Dir: dir}
	}
	// Asked again rather than assumed: the command can succeed and still not cover the directory,
	// and finding that out now is better than finding it out as a missing IWAD.
	if !e.Reaches(dir) {
		return ErrSandboxed{Dir: dir}
	}
	say(log, "Flatpak now lets UZDoom into "+dir)
	return nil
}

func say(log func(string), s string) {
	if log != nil {
		log(s)
	}
}

// Reaches says whether the engine can read and write dir. Outside a sandbox the answer is always
// yes: only Flatpak decides what a program may see, and it decides it for broom's data directory
// as much as for anything else — the IWADs in shared/ and the games' files both live there, so
// without permission the engine starts and finds nothing, which looks exactly like a download that
// never happened.
func (e Engine) Reaches(dir string) bool {
	if !e.Flatpak {
		return true
	}
	out, err := exec.Command("flatpak", "info", "--show-permissions", FlatpakID).Output()
	if err != nil {
		// Unable to tell: better to let the game start and fail on its own than to refuse to run
		// it over a question that could not be asked.
		return true
	}
	return sandboxReaches(string(out), dir, os.Getenv("HOME"))
}

// sandboxReaches reads the permissions as flatpak prints them and says whether dir is among what
// the sandbox may write.
//
// The reading has four traps. An entry ending in ":ro" is read-only and does not count, because
// broom keeps the saves, the screenshots and the configuration under the same directory. "home"
// and "host" are names rather than paths and cover everything below them. A path may be written
// with a leading "~", which flatpak expands against the user's home and not against the working
// directory. And an entry beginning with "!" is a denial, which `flatpak override --nofilesystem`
// writes and which **overrules** any wider permission: with "home" granted and "!~/.local/share/
// broom" denied, reading only the first would give exactly the wrong answer.
func sandboxReaches(permissions, dir, home string) bool {
	allowed := false
	for line := range strings.SplitSeq(permissions, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "filesystems=") {
			continue
		}
		for entry := range strings.SplitSeq(strings.TrimPrefix(line, "filesystems="), ";") {
			if entry == "" {
				continue
			}
			denied := strings.HasPrefix(entry, "!")
			entry = strings.TrimPrefix(entry, "!")

			// The suffix says how, not where: read-only access is not enough. A denial has no
			// suffix to weigh, it simply takes the directory away.
			path, mode, _ := strings.Cut(entry, ":")
			if mode == "ro" && !denied {
				continue
			}
			switch path {
			case "host", "host-os":
				path = "/"
			case "home":
				path = home
			case "":
				continue
			}
			if strings.HasPrefix(path, "~/") {
				path = filepath.Join(home, path[2:])
			}
			if !covers(path, dir) {
				continue
			}
			if denied {
				return false
			}
			allowed = true
		}
	}
	return allowed
}

// covers says whether the permission on path reaches dir.
func covers(path, dir string) bool {
	path = strings.TrimSuffix(path, "/")
	return dir == path || path == "" || strings.HasPrefix(dir, path+"/")
}
