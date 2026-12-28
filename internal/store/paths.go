// Package store handles the XDG paths and the installation state of the games.
package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"slices"

	"broom/internal/art"
	"broom/internal/catalog"
)

// DefaultCatalogDir returns $XDG_CONFIG_HOME/broom/catalog.
func DefaultCatalogDir() (string, error) { return catalog.DefaultDir() }

// DataDir returns $XDG_DATA_HOME/broom, or ~/.local/share/broom when the variable is unset or is
// not an absolute path (the XDG specification requires it to be ignored).
func DataDir() (string, error) {
	if runtime.GOOS == "windows" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(dir, "broom", "data"), nil
	}
	if dir := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "broom"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "broom"), nil
}

// DownloadsDir returns the directory of the downloaded archives, inside the cache: they can be
// deleted without losing anything, and they are reused by several games.
func DownloadsDir() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "broom", "downloads"), nil
}

// CachedCatalog returns the file the downloaded catalogue is kept in. It lives in the cache and
// not among the data because it can be fetched again: what would be lost by deleting it is a round
// trip, not anything the user made. Nothing else in broom is written there by hand, and a machine
// that has never fetched it simply has no such file.
func CachedCatalog() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "broom", "catalog.yaml"), nil
}

// CachedCovers returns the directory of the pictures downloaded along with the catalogue.
func CachedCovers() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "broom", "covers"), nil
}

// Layout works out broom's data paths starting from the data directory.
type Layout struct {
	Root string
}

// Shared is the directory of the IWADs shared between games.
func (l Layout) Shared() string { return filepath.Join(l.Root, "shared") }

// Game is the directory holding everything to do with game id.
func (l Layout) Game(id string) string { return filepath.Join(l.Root, "games", id) }

// Files is the directory of the files loaded by game id.
func (l Layout) Files(id string) string { return filepath.Join(l.Game(id), "files") }

// Config is the configuration of game id, used only by the games that bring one of their own.
// It is copied out of the package once, so that the user's changes survive.
func (l Layout) Config(id string) string { return filepath.Join(l.Game(id), "config.ini") }

// Saves is the save directory of game id.
func (l Layout) Saves(id string) string { return filepath.Join(l.Game(id), "saves") }

// Screenshots is the screenshot directory of game id.
func (l Layout) Screenshots(id string) string { return filepath.Join(l.Game(id), "screenshots") }

// Log is the file holding the output of the last session of game id.
func (l Layout) Log(id string) string { return filepath.Join(l.Game(id), "last-run.log") }

// StateFile is the file that marks the installation of game id as complete.
func (l Layout) StateFile(id string) string { return filepath.Join(l.Game(id), "installed.json") }

// State is the content of installed.json. It is written last, once the installation is finished:
// if it is missing, the game is to be installed from scratch.
type State struct {
	// Sources are the sha256 of the downloaded files, in the order of the YAML. If the YAML
	// changes they no longer match and the game comes out as needing an update.
	Sources []string `json:"sources"`
	// Files are the names of the files installed into files/.
	Files []string `json:"files"`
}

// ReadState reads installed.json of game id.
func (l Layout) ReadState(id string) (State, error) {
	b, err := os.ReadFile(l.StateFile(id))
	if err != nil {
		return State{}, err
	}
	var s State
	if err := json.Unmarshal(b, &s); err != nil {
		return State{}, fmt.Errorf("%s: %w", l.StateFile(id), err)
	}
	return s, nil
}

// WriteState writes installed.json of game id, going through a temporary file.
func (l Layout) WriteState(id string, s State) error {
	if err := os.MkdirAll(l.Game(id), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := l.StateFile(id) + ".part"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, l.StateFile(id))
}

// Remove deletes game id. With keepSaves the saves and screenshots stay and everything else goes:
// files, configuration, log and installation state.
func (l Layout) Remove(id string, keepSaves bool) error {
	if !keepSaves {
		return os.RemoveAll(l.Game(id))
	}
	for _, p := range []string{l.Files(id), l.Config(id), l.Log(id), l.StateFile(id)} {
		if err := os.RemoveAll(p); err != nil {
			return err
		}
	}
	return nil
}

// CoverCandidates lists the files that may hold the game's title screen, in the order the engine
// itself resolves overrides: the game's own files first, the last of them first because a later
// -file overrides an earlier one, and the shared IWAD only as a fallback. That is why a mod shows
// its own title and not the IWAD's.
func (l Layout) CoverCandidates(g catalog.Game) []string {
	var paths []string
	// The user's own choice comes first: covers/<id>.png or .jpg, beside the entry.
	if filepath.IsAbs(g.Source) || filepath.Ext(g.Source) != "" {
		beside := filepath.Join(filepath.Dir(g.Source), "covers", g.ID)
		paths = appendExisting(paths, beside+".png", beside+".jpg")
	}
	// A picture the entry names comes before anything read out of the game, because it was named
	// for exactly this and the game may have no title screen at all to fall back on.
	if g.Cover != "" {
		paths = append(paths, filepath.Join(l.Files(g.ID), filepath.FromSlash(g.Cover)))
	}
	if dir, err := CachedCovers(); err == nil {
		paths = appendExisting(paths, filepath.Join(dir, g.ID+".png"))
	}
	installed := g.InstalledFiles()
	for i := len(installed) - 1; i >= 0; i-- {
		paths = append(paths, filepath.Join(l.Files(g.ID), filepath.FromSlash(installed[i].Path)))
	}
	if key := g.IWADKey(); key != "" {
		paths = append(paths, filepath.Join(l.Shared(), catalog.IWADs[key]))
	}
	return paths
}

func appendExisting(paths []string, candidates ...string) []string {
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			paths = append(paths, p)
		}
	}
	return paths
}

// Cover returns the picture of game g and where it came from. Nothing has to be installed.
func (l Layout) Cover(g catalog.Game) (image.Image, string, error) {
	img, from, err := art.First(l.CoverCandidates(g))
	if err == nil {
		return img, from, nil
	}
	if b := catalog.BuiltinCover(g.ID); b != nil {
		img, _, err := image.Decode(bytes.NewReader(b))
		return img, "broom itself", err
	}
	return nil, "", err
}

// Install is the installation state of a game.
type Install int

const (
	NotInstalled Install = iota // installed.json is missing, or some files are
	Outdated                    // installed, but the YAML points at different files
	Installed                   // ready to play
)

// String is the description meant for people.
func (i Install) String() string {
	switch i {
	case Installed:
		return "installed"
	case Outdated:
		return "needs updating"
	}
	return "not installed"
}

// Key is the stable name used in the JSON output.
func (i Install) Key() string {
	switch i {
	case Installed:
		return "installed"
	case Outdated:
		return "outdated"
	}
	return "not_installed"
}

// InstallState compares the installation of g with what its YAML says.
func (l Layout) InstallState(g catalog.Game) Install {
	// A game that only uses the shared IWAD has nothing to install: it is ready by definition.
	if len(g.Files) == 0 {
		return Installed
	}

	state, err := l.ReadState(g.ID)
	if err != nil {
		return NotInstalled
	}

	sources := make([]string, 0, len(g.Files))
	for _, f := range g.Files {
		sources = append(sources, f.Signature())
	}
	if !slices.Equal(state.Sources, sources) {
		return Outdated
	}
	for _, f := range g.InstalledFiles() {
		if _, err := os.Stat(filepath.Join(l.Files(g.ID), filepath.FromSlash(f.Path))); err != nil {
			return NotInstalled
		}
	}
	return Installed
}
