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
func (e Engine) Run(g catalog.Game, l store.Layout) error {
	args := Args(g, l)
	if err := CheckPaths(args, g, l); err != nil {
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
