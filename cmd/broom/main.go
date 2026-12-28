// Command broom: a terminal launcher for UZDoom games and mods.
//
// The commands are also meant to be driven by another program: `list --json` describes the
// catalogue, `play` launches the game and the exit codes say what went wrong.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"

	"broom/internal/art"
	"broom/internal/catalog"
	"broom/internal/desktop"
	"broom/internal/engine"
	"broom/internal/fetch"
	"broom/internal/iwad"
	"broom/internal/store"
	"broom/internal/torrent"
	"broom/internal/tui"
)

// Exit codes, stable: a launcher can rely on them.
const (
	exitOK        = 0 // all good
	exitError     = 1 // generic error (unreadable catalogue, missing engine, ...)
	exitUsage     = 2 // wrong command or arguments
	exitNoGame    = 3 // the game is not in the catalogue
	exitNotReady  = 4 // the game is not installed, or needs updating
	exitNoIWAD    = 5 // the IWAD is missing from shared/
	exitEngineErr = 6 // the engine started and exited with an error
)

const usage = `usage: broom [command] [options]

with no command the TUI opens.

commands:
  tui [--catalog DIR] [--engine PATH] [--seed] opens the TUI; --seed shares its torrents while open
  newid                                        prints a new id to put in a YAML
  validate [--catalog DIR]                     checks the catalogue's YAML files
  list [--catalog DIR] [--engine PATH] [--json] lists the games and their state
  install [--catalog DIR] [--force] ID         installs the game
  cmdline [--catalog DIR] [--engine PATH] ID   prints the command line that launches a game
  play [--catalog DIR] [--engine PATH] ID      launches the game
  desktop [--catalog DIR] [--remove] ID        creates (or removes) the applications menu entry
  cover [--catalog DIR] [--width N] ID         draws the game's title screen in the terminal
  catalog [--url U] [--update]                 state of the downloaded catalogue, or fetches it
  iwad [--dir PATH] [--import] [--download]    state of the IWADs in shared/

exit codes:
  0 ok   1 error   2 wrong usage   3 no such game
  4 game not installed   5 IWAD missing   6 the engine exited with an error
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		return tuiCmd(nil, stdout, stderr)
	}
	switch args[0] {
	case "tui":
		return tuiCmd(args[1:], stdout, stderr)
	case "newid":
		if len(args) > 1 {
			fmt.Fprintln(stderr, "newid takes no arguments")
			return exitUsage
		}
		fmt.Fprintln(stdout, catalog.NewID())
		return exitOK
	case "validate":
		return validate(args[1:], stdout, stderr)
	case "list":
		return list(args[1:], stdout, stderr)
	case "install":
		return installCmd(args[1:], stdout, stderr)
	case "cmdline":
		return cmdline(args[1:], stdout, stderr)
	case "play":
		return play(args[1:], stdout, stderr)
	case "desktop":
		return desktopCmd(args[1:], stdout, stderr)
	case "cover":
		return coverCmd(args[1:], stdout, stderr)
	case "catalog":
		return catalogCmd(args[1:], stdout, stderr)
	case "iwad":
		return iwadCmd(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return exitOK
	default:
		fmt.Fprintf(stderr, "unknown command: %s\n\n%s", args[0], usage)
		return exitUsage
	}
}

// catalogFlag registers --catalog on fs.
// fail prints an error and gives back the code to exit with, so a command reads as its steps
// rather than as the same four lines twenty times over.
func fail(w io.Writer, err error) int {
	fmt.Fprintln(w, "error:", err)
	return exitError
}

func catalogFlag(fs *flag.FlagSet) *string {
	return fs.String("catalog", "", "catalogue directory (default: $XDG_CONFIG_HOME/broom/catalog)")
}

// engineFlag registers --engine on fs.
func engineFlag(fs *flag.FlagSet) *string {
	return fs.String("engine", "", "path of UZDoom (default: autodetection)")
}

// catalogDir returns dir, or the default catalogue directory when dir is empty.
func catalogDir(dir string) (string, error) {
	if dir != "" {
		return dir, nil
	}
	return store.DefaultCatalogDir()
}

// parseFlags interprets args and returns the exit code when the command has to stop.
func parseFlags(fs *flag.FlagSet, args []string) (exit int, done bool) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK, true
		}
		return exitUsage, true
	}
	return exitOK, false
}

// setup loads the catalogue and prepares the data paths, which nearly every command needs.
func setup(dirFlag string, stderr io.Writer) (games []catalog.Game, problems []catalog.Problem, l store.Layout, dir string, code int) {
	dir, err := catalogDir(dirFlag)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return nil, nil, l, "", exitError
	}
	cached, _ := store.CachedCatalog()
	games, problems, err = catalog.LoadAll(dir, cached)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return nil, nil, l, "", exitError
	}
	data, err := store.DataDir()
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return nil, nil, l, "", exitError
	}
	return games, problems, store.Layout{Root: data}, dir, exitOK
}

// findGame looks the game id up among the valid ones.
func findGame(games []catalog.Game, id, dir string, problems int, stderr io.Writer) (catalog.Game, int) {
	i := slices.IndexFunc(games, func(g catalog.Game) bool { return g.ID == id })
	if i < 0 {
		fmt.Fprintf(stderr, "error: game %q not found in %s", id, dir)
		if problems > 0 {
			fmt.Fprintf(stderr, " (%d invalid files: check them with broom validate)", problems)
		}
		fmt.Fprintln(stderr)
		return catalog.Game{}, exitNoGame
	}
	return games[i], exitOK
}

// iwadReady says whether the game's IWAD is ready in shared/. Games bringing their own always are.
func iwadReady(g catalog.Game, l store.Layout) bool {
	key := g.IWADKey()
	if key == "" {
		return true
	}
	st, err := iwad.Resolve(key, l.Shared(), nil)
	return err == nil && st.Ready()
}

func validate(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dirFlag := catalogFlag(fs)
	if code, done := parseFlags(fs, args); done {
		return code
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "unexpected arguments: %s\n", strings.Join(fs.Args(), " "))
		return exitUsage
	}

	dir, err := catalogDir(*dirFlag)
	if err != nil {
		return fail(stderr, err)
	}
	games, problems, err := catalog.Load(dir)
	if err != nil {
		return fail(stderr, err)
	}
	for _, g := range games {
		fmt.Fprintf(stdout, "ok      %s (%s)\n", g.Source, g.ID)
	}
	for _, p := range problems {
		fmt.Fprintf(stdout, "error   %s\n", p.Path)
		for line := range strings.SplitSeq(p.Err.Error(), "\n") {
			fmt.Fprintf(stdout, "        - %s\n", line)
		}
	}
	fmt.Fprintf(stdout, "\n%d valid, %d with errors\n", len(games), len(problems))

	if len(problems) > 0 {
		return exitError
	}
	return exitOK
}

// jsonOutput is the format of `broom list --json`. schema changes only when it changes in an
// incompatible way: whoever relies on it can check.
type jsonOutput struct {
	Schema   int           `json:"schema"`
	DataDir  string        `json:"data_dir"`
	Catalog  string        `json:"catalog_dir"`
	Engine   *jsonEngine   `json:"engine"`
	Games    []jsonGame    `json:"games"`
	Problems []jsonProblem `json:"problems"`
}

type jsonEngine struct {
	Command []string `json:"command"`
	Flatpak bool     `json:"flatpak"`
}

type jsonGame struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Author      string   `json:"author,omitempty"`
	Description string   `json:"description,omitempty"`
	Source      string   `json:"source"`
	IWAD        string   `json:"iwad"`
	IWADReady   bool     `json:"iwad_ready"`
	Install     string   `json:"install"`
	Playable    bool     `json:"playable"`
	Dir         string   `json:"dir"`
	Files       []string `json:"files"`
	Args        []string `json:"args"`
}

type jsonProblem struct {
	Path  string `json:"path"`
	Error string `json:"error"`
}

func list(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dirFlag := catalogFlag(fs)
	enginePath := engineFlag(fs)
	asJSON := fs.Bool("json", false, "print as JSON, to be read by another program")
	if code, done := parseFlags(fs, args); done {
		return code
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "unexpected arguments: %s\n", strings.Join(fs.Args(), " "))
		return exitUsage
	}

	games, problems, l, dir, code := setup(*dirFlag, stderr)
	if code != exitOK {
		return code
	}
	eng, engErr := engine.Detect(*enginePath)

	if !*asJSON {
		for _, g := range games {
			state := l.InstallState(g)
			line := fmt.Sprintf("%-14s %s  %s", state, g.ID, g.Name)
			if !iwadReady(g, l) {
				line += fmt.Sprintf(" (IWAD %s is missing)", g.IWADKey())
			}
			fmt.Fprintln(stdout, line)
		}
		for _, p := range problems {
			fmt.Fprintf(stderr, "problem: %s: %s\n", p.Path, strings.SplitN(p.Err.Error(), "\n", 2)[0])
		}
		if engErr != nil {
			fmt.Fprintln(stderr, "note:", engErr)
		}
		return exitOK
	}

	out := jsonOutput{Schema: 1, DataDir: l.Root, Catalog: dir, Games: []jsonGame{}, Problems: []jsonProblem{}}
	if engErr == nil {
		out.Engine = &jsonEngine{Command: eng.Command, Flatpak: eng.Flatpak}
	}
	for _, g := range games {
		files := []string{}
		for _, f := range g.InstalledFiles() {
			files = append(files, f.Path)
		}
		state := l.InstallState(g)
		ready := iwadReady(g, l)
		out.Games = append(out.Games, jsonGame{
			ID: g.ID, Name: g.Name, Author: g.Author, Description: g.Description,
			Source:   g.Source,
			IWAD:     g.IWADKey(),
			Install:  state.Key(),
			Playable: state == store.Installed && ready,
			Dir:      l.Game(g.ID),
			Files:    files,
			Args:     engine.Args(g, l),

			IWADReady: ready,
		})
	}
	for _, p := range problems {
		out.Problems = append(out.Problems, jsonProblem{Path: p.Path, Error: p.Err.Error()})
	}

	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		return fail(stderr, err)
	}
	return exitOK
}

func tuiCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("tui", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dirFlag := catalogFlag(fs)
	enginePath := engineFlag(fs)
	seed := fs.Bool("seed", false, "share the torrents downloaded in this session until broom is closed")
	if code, done := parseFlags(fs, args); done {
		return code
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "unexpected arguments: %s\n", strings.Join(fs.Args(), " "))
		return exitUsage
	}

	dir, err := catalogDir(*dirFlag)
	if err != nil {
		return fail(stderr, err)
	}
	data, err := store.DataDir()
	if err != nil {
		return fail(stderr, err)
	}
	if err := tui.Run(dir, store.Layout{Root: data}, *enginePath, *seed); err != nil {
		return fail(stderr, err)
	}
	return exitOK
}

func installCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dirFlag := catalogFlag(fs)
	force := fs.Bool("force", false, "reinstall even when the game already looks installed")
	if code, done := parseFlags(fs, args); done {
		return code
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: broom install [--catalog DIR] [--force] ID")
		return exitUsage
	}

	games, problems, l, dir, code := setup(*dirFlag, stderr)
	if code != exitOK {
		return code
	}
	g, code := findGame(games, fs.Arg(0), dir, len(problems), stderr)
	if code != exitOK {
		return code
	}

	if l.InstallState(g) == store.Installed && !*force {
		fmt.Fprintf(stdout, "%s is already installed in %s\n", g.ID, l.Game(g.ID))
		return exitOK
	}
	// From the command line we exit as soon as we are done, so no sharing is kept up.
	defer torrent.CloseAll()
	err := fetch.Install(context.Background(), g, l, fetch.Options{
		Log: func(s string) { fmt.Fprintln(stdout, s) },
		// The archive is thrown away once its files are in place, unless one of the other games
		// still needs it: the three Ashes episodes share one 666 MiB package.
		Keep: fetch.KeepShared(games, l),
	})
	if err != nil {
		return fail(stderr, err)
	}
	fmt.Fprintf(stdout, "%s installed in %s\n", g.ID, l.Game(g.ID))

	if !iwadReady(g, l) {
		fmt.Fprintf(stderr, "the IWAD %s is still missing: try broom iwad --import\n", g.IWADKey())
		return exitNoIWAD
	}
	return exitOK
}

func cmdline(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("cmdline", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dirFlag := catalogFlag(fs)
	enginePath := engineFlag(fs)
	if code, done := parseFlags(fs, args); done {
		return code
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: broom cmdline [--catalog DIR] [--engine PATH] ID")
		return exitUsage
	}

	games, problems, l, dir, code := setup(*dirFlag, stderr)
	if code != exitOK {
		return code
	}
	g, code := findGame(games, fs.Arg(0), dir, len(problems), stderr)
	if code != exitOK {
		return code
	}
	eng, err := engine.Detect(*enginePath)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		fmt.Fprintln(stderr, "to point at the engine by hand: broom cmdline --engine PATH", g.ID)
		return exitError
	}
	if err := engine.CheckPaths(engine.Args(g, l), g, l); err != nil {
		return fail(stderr, err)
	}

	fmt.Fprintln(stdout, engine.Quote(eng.Argv(g, l)))
	// Said only when it is true. The note used to be printed whenever the engine was a Flatpak,
	// permission granted or not, which taught one to skip past it.
	if !eng.Reaches(l.Root) {
		fmt.Fprintf(stderr, "note: UZDoom runs in Flatpak and cannot see %s. Allow it with:\n  %s\n",
			l.Root, engine.FlatpakShare(l.Root))
	}
	return exitOK
}

// readyToPlay says whether the game can be started at all, and why not when it cannot.
func readyToPlay(g catalog.Game, l store.Layout, stderr io.Writer) int {
	switch l.InstallState(g) {
	case store.NotInstalled:
		fmt.Fprintf(stderr, "error: %s is not installed: broom install %s\n", g.ID, g.ID)
		return exitNotReady
	case store.Outdated:
		fmt.Fprintf(stderr, "error: %s needs updating: broom install --force %s\n", g.ID, g.ID)
		return exitNotReady
	}
	if !iwadReady(g, l) {
		fmt.Fprintf(stderr, "error: the IWAD %s is missing from %s: try broom iwad --import\n",
			g.IWADKey(), l.Shared())
		return exitNoIWAD
	}
	return exitOK
}

func play(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("play", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dirFlag := catalogFlag(fs)
	enginePath := engineFlag(fs)
	if code, done := parseFlags(fs, args); done {
		return code
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: broom play [--catalog DIR] [--engine PATH] ID")
		return exitUsage
	}

	games, problems, l, dir, code := setup(*dirFlag, stderr)
	if code != exitOK {
		return code
	}
	g, code := findGame(games, fs.Arg(0), dir, len(problems), stderr)
	if code != exitOK {
		return code
	}

	if code := readyToPlay(g, l, stderr); code != exitOK {
		return code
	}

	eng, err := engine.Detect(*enginePath)
	if err != nil {
		return fail(stderr, err)
	}
	if err := engine.CheckPaths(engine.Args(g, l), g, l); err != nil {
		return fail(stderr, err)
	}
	for _, d := range []string{l.Saves(g.ID), l.Screenshots(g.ID)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return fail(stderr, err)
		}
	}
	logFile, err := os.Create(l.Log(g.ID))
	if err != nil {
		return fail(stderr, err)
	}
	defer logFile.Close()

	// Asked for before anything is started: without it the engine comes up, sees neither the IWAD
	// nor the game's files, and reports the IWAD as missing.
	if err := eng.Ensure(l.Root, func(s string) { fmt.Fprintln(stdout, s) }); err != nil {
		return fail(stderr, err)
	}

	// The engine's output goes into the log: the terminal stays free for the TUI.
	argv := eng.Argv(g, l)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdout, cmd.Stderr = logFile, logFile
	fmt.Fprintf(stdout, "starting %s (%s); output in %s\n", g.Name, g.ID, l.Log(g.ID))

	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			fmt.Fprintf(stderr, "the engine exited with code %d; log in %s\n", exitErr.ExitCode(), l.Log(g.ID))
			return exitEngineErr
		}
		return fail(stderr, err)
	}
	return exitOK
}

// desktopCmd creates the applications menu entry of an installed game, or removes it. The entry
// runs `broom play ID`, so it does not duplicate the launching logic: fixing it here fixes it for
// whoever launches from the menu too.
func desktopCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("desktop", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dirFlag := catalogFlag(fs)
	remove := fs.Bool("remove", false, "removes the menu entry instead of creating it")
	if code, done := parseFlags(fs, args); done {
		return code
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: broom desktop [--catalog DIR] [--remove] ID")
		return exitUsage
	}

	games, problems, l, dir, code := setup(*dirFlag, stderr)
	if code != exitOK {
		return code
	}
	g, code := findGame(games, fs.Arg(0), dir, len(problems), stderr)
	if code != exitOK {
		return code
	}

	// The catalogue is recorded in the entry: a game living in a non-default catalogue would
	// otherwise not be found from the menu.
	opts := desktop.Options{Catalog: dir}

	if *remove {
		if err := desktop.Remove(g.ID, opts); err != nil {
			return fail(stderr, err)
		}
		desktop.Refresh(opts)
		fmt.Fprintf(stdout, "menu entry of %s removed\n", g.ID)
		return exitOK
	}

	// An entry pointing at a game that is not installed would give an icon failing on click,
	// with no explanation: better to say so now.
	if l.InstallState(g) != store.Installed {
		fmt.Fprintf(stderr, "error: %s is not installed: broom install %s\n", g.ID, g.ID)
		return exitNotReady
	}

	path, err := desktop.Write(g, opts)
	if err != nil {
		return fail(stderr, err)
	}
	desktop.Refresh(opts)
	fmt.Fprintf(stdout, "menu entry created: %s\n", path)
	return exitOK
}

// coverCmd draws the game's title screen in the terminal. Doom-engine games carry their own
// cover — the screen they show when they start — so there is nothing to download and nothing to
// redistribute: the picture is already inside the file that was installed.
func coverCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("cover", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dirFlag := catalogFlag(fs)
	width := fs.Int("width", 80, "width in columns; 80 gives the 80x25 of a text mode screen")
	blocks := fs.String("blocks", "", "characters to draw with: sextant or half; empty follows BROOM_BLOCKS")
	if code, done := parseFlags(fs, args); done {
		return code
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: broom cover [--catalog DIR] [--width N] ID")
		return exitUsage
	}

	term := art.Terminal()
	switch *blocks {
	case "":
	case "sextant":
		term.Blocks = art.Sextant
	case "half":
		term.Blocks = art.Half
	default:
		fmt.Fprintln(stderr, "usage: --blocks takes sextant or half")
		return exitUsage
	}

	games, problems, l, dir, code := setup(*dirFlag, stderr)
	if code != exitOK {
		return code
	}
	g, code := findGame(games, fs.Arg(0), dir, len(problems), stderr)
	if code != exitOK {
		return code
	}

	img, from, err := l.Cover(g)
	if err != nil {
		return fail(stderr, err)
	}
	b := img.Bounds()
	fmt.Fprintf(stderr, "%s — %dx%d from %s\n", g.Name, b.Dx(), b.Dy(), from)
	fmt.Fprintln(stdout, art.ANSI(img, *width, term))
	return exitOK
}

// downloadIWAD gets a free IWAD from its official source.
func downloadIWAD(key, shared string, stdout io.Writer) (string, error) {
	s, ok := iwad.Sources[key]
	if !ok {
		return "", fmt.Errorf("%s cannot be downloaded", key)
	}
	cache, err := store.DownloadsDir()
	if err != nil {
		return "", err
	}
	return iwad.Fetch(context.Background(), s, shared, cache, fetch.Options{
		Log: func(r string) { fmt.Fprintln(stdout, "  "+r) },
	})
}

// dirList collects the repetitions of --dir.
type dirList []string

func (d *dirList) String() string { return strings.Join(*d, ", ") }

func (d *dirList) Set(v string) error {
	*d = append(*d, v)
	return nil
}

func iwadCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("iwad", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dirFlag := catalogFlag(fs)
	var userDirs dirList
	fs.Var(&userDirs, "dir", "directory to look for IWADs in (can be repeated)")
	doImport := fs.Bool("import", false, "copies the IWADs found on the disk into shared/")
	doDownload := fs.Bool("download", false, "downloads the free IWADs that are missing (Freedoom)")
	if code, done := parseFlags(fs, args); done {
		return code
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "unexpected arguments: %s\n", strings.Join(fs.Args(), " "))
		return exitUsage
	}

	games, _, l, _, code := setup(*dirFlag, stderr)
	if code != exitOK {
		return code
	}

	shared := l.Shared()
	search := iwad.SearchDirs(userDirs)
	toImport, missing := 0, 0
	for _, key := range iwad.Required(games) {
		st, err := iwad.Resolve(key, shared, search)
		switch {
		case err != nil && *doDownload && iwad.Free[key]:
			p, err := downloadIWAD(key, shared, stdout)
			if err != nil {
				missing++
				fmt.Fprintf(stdout, "error         %-10s %v\n", key, err)
				continue
			}
			fmt.Fprintf(stdout, "downloaded    %-10s %s\n", key, p)

		case err != nil:
			missing++
			fmt.Fprintf(stdout, "missing       %-10s %s", key, st.File)
			if iwad.Free[key] {
				fmt.Fprint(stdout, " (free: get it with broom iwad --download)")
			}
			fmt.Fprintln(stdout)
		case st.Ready():
			fmt.Fprintf(stdout, "ready         %-10s %s\n", key, st.Shared)
		case *doImport:
			p, err := iwad.Import(st, shared)
			if err != nil {
				missing++
				fmt.Fprintf(stdout, "error         %-10s %v\n", key, err)
				continue
			}
			fmt.Fprintf(stdout, "imported      %-10s %s\n", key, p)
		default:
			toImport++
			fmt.Fprintf(stdout, "to import     %-10s %s\n", key, st.Source)
		}
	}
	if toImport > 0 {
		fmt.Fprintln(stderr, "to copy them into shared/: broom iwad --import")
	}
	if missing > 0 && !*doDownload {
		fmt.Fprintln(stderr, "to download the free ones: broom iwad --download")
	}
	if missing > 0 {
		return exitNoIWAD
	}
	return exitOK
}

// defaultCatalogURL is where the published catalogue is fetched from. It is one file holding every
// entry, because one request beats one per game and because the address has to stay the same while
// its contents change.
const defaultCatalogURL = "https://raw.githubusercontent.com/corzani/broom/master/catalog.yaml"

// catalogCmd shows what has been downloaded, or fetches it again.
func catalogCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("catalog", flag.ContinueOnError)
	fs.SetOutput(stderr)
	url := fs.String("url", defaultCatalogURL, "where to fetch the catalogue from")
	update := fs.Bool("update", false, "fetch it again")
	if code, done := parseFlags(fs, args); done {
		return code
	}

	path, err := store.CachedCatalog()
	if err != nil {
		return fail(stderr, err)
	}

	if *update {
		n, changed, err := fetch.Catalog(context.Background(), *url, path, fetch.Options{
			Log: func(s string) { fmt.Fprintln(stdout, s) },
		})
		if err != nil {
			return fail(stderr, err)
		}
		what := "unchanged"
		if changed {
			what = "updated"
		}
		fmt.Fprintf(stdout, "%s: %d game(s) in %s\n", what, n, path)
		if dir, err := store.CachedCovers(); err == nil {
			if _, err := fetch.Covers(context.Background(), *url, path, dir, fetch.Options{
				Log: func(s string) { fmt.Fprintln(stderr, s) },
			}); err != nil {
				fmt.Fprintln(stderr, "warning: covers:", err)
			}
		}
		return exitOK
	}

	info, err := os.Stat(path)
	if err != nil {
		fmt.Fprintf(stdout, "no catalogue has been downloaded yet; fetch it with: broom catalog --update\n")
		return exitOK
	}
	f, err := os.Open(path)
	if err != nil {
		return fail(stderr, err)
	}
	defer f.Close()
	games, err := catalog.ParseAll(f, "(downloaded)")
	if err != nil {
		return fail(stderr, err)
	}
	fmt.Fprintf(stdout, "%d game(s), fetched %s, in %s\n", len(games), info.ModTime().Format("2006-01-02 15:04"), path)
	for _, g := range games {
		fmt.Fprintf(stdout, "  %-12s %s\n", g.ID, g.Name)
	}
	return exitOK
}
