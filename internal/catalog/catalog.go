// Package catalog reads and validates the YAML files that describe the games.
package catalog

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v3"
)

// Game is a game of the catalogue, as described by its YAML file.
//
// There are two ways of saying how it is launched, and they do not mix:
//   - short form: `iwad` or `iwad_file`, plus `launch`. The load order is the one of `files` and
//     each file's option is worked out from its extension.
//   - explicit form: `command`, which lists the options in the wanted order.
type Game struct {
	ID          string  `yaml:"id"`
	Name        string  `yaml:"name"`
	Author      string  `yaml:"author"`
	Description string  `yaml:"description"`
	IWAD        string  `yaml:"iwad"`
	IWADFile    string  `yaml:"iwad_file"`
	Files       []File  `yaml:"files"`
	Launch      Launch  `yaml:"launch"`
	Command     Command `yaml:"command"`

	// Source is the YAML file the game was read from.
	Source string `yaml:"-"`
}

// File is a source the game takes one or more files from. The order in Game.Files is the
// installation order.
type File struct {
	URL string `yaml:"url"`
	// FileName is what the downloaded file is called. It is optional: without it the name is the
	// last part of the URL, which is right for a link that ends in the file. It is needed when the
	// URL does not say — a mirror or a redirect ending in an identifier — because the name is what
	// tells broom the kind of the file, and what a file that is not an archive is saved as.
	FileName string      `yaml:"name"`
	SHA256   string      `yaml:"sha256"` // of the downloaded artefact; absent for torrents
	Dir      string      `yaml:"dir"`    // optional subdirectory inside files/
	Load     []LoadEntry `yaml:"load"`
}

// LoadEntry is a file taken from a source that holds many: an archive or a torrent. It is written
// as a string when the hash of the source is enough to guarantee everything, or as a mapping with
// its own sha256 when the source has no single hash to check, as is the case with torrents.
type LoadEntry struct {
	Path   string `yaml:"path"`
	SHA256 string `yaml:"sha256"`
}

// UnmarshalYAML accepts both the string and the mapping, and rejects unknown keys the way the rest
// of the catalogue does.
func (e *LoadEntry) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		return node.Decode(&e.Path)
	}
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("load: a path, or a mapping with path and sha256, is needed")
	}

	for i := 0; i+1 < len(node.Content); i += 2 {
		switch key := node.Content[i].Value; key {
		case "path":
			if err := node.Content[i+1].Decode(&e.Path); err != nil {
				return err
			}
		case "sha256":
			if err := node.Content[i+1].Decode(&e.SHA256); err != nil {
				return err
			}
		default:
			return fmt.Errorf("load: unknown field %q", key)
		}
	}
	return nil
}

// Launch holds the launch options of the short form.
type Launch struct {
	Skill int      `yaml:"skill"`
	Map   string   `yaml:"map"`
	Args  []string `yaml:"args"`
}

// empty says whether the launch block is absent.
func (l Launch) empty() bool { return l.Skill == 0 && l.Map == "" && len(l.Args) == 0 }

// Command is the explicit command line: each entry is an option followed by its values, for
// instance [-file, one.pk3, two.pk3]. Files are referred to by name, standard IWADs by key.
type Command [][]string

// UnmarshalYAML also accepts numbers and booleans as values, so that `[-skill, 4]` needs no quotes.
func (c *Command) UnmarshalYAML(node *yaml.Node) error {
	var raw [][]any
	if err := node.Decode(&raw); err != nil {
		return err
	}

	out := make(Command, 0, len(raw))
	for i, group := range raw {
		values := make([]string, 0, len(group))
		for j, v := range group {
			switch v.(type) {
			case string, int, float64, bool:
				values = append(values, fmt.Sprint(v))
			default:
				return fmt.Errorf("command[%d][%d]: value not allowed", i, j)
			}
		}
		out = append(out, values)
	}
	*c = out
	return nil
}

// IWADs maps the allowed values of the standard IWAD to the name of the file to look for.
var IWADs = map[string]string{
	"doom":      "doom.wad",
	"doom2":     "doom2.wad",
	"tnt":       "tnt.wad",
	"plutonia":  "plutonia.wad",
	"heretic":   "heretic.wad",
	"hexen":     "hexen.wad",
	"freedoom1": "freedoom1.wad",
	"freedoom2": "freedoom2.wad",
}

// managedArgs are the options the short form sets by itself: they are forbidden in `launch.args`.
var managedArgs = []string{"-iwad", "-file", "-deh", "-bex", "-savedir", "-shotdir", "-config", "-skill", "-warp", "+map"}

// ownArgs are the options broom always adds: not even `command` may use them.
var ownArgs = []string{"-savedir", "-shotdir"}

// engineFiles are files UZDoom already loads by itself. The standalone Windows packages include
// copies of their own GZDoom, which must never be loaded.
var engineFiles = []string{"gzdoom.pk3", "uzdoom.pk3", "game_support.pk3", "game_widescreen_gfx.pk3", "lights.pk3", "brightmaps.pk3"}

var (
	idRe     = regexp.MustCompile(`^[0-9a-f]{12}$`)
	sha256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Kind is the type of a file, worked out from its extension.
type Kind int

const (
	KindUnsupported Kind = iota
	KindArchive          // .zip: has to be extracted
	KindResource         // .wad, .pk3, .pk7: -file or -iwad
	KindDeh              // .deh: -deh
	KindBex              // .bex: -bex
	KindConfig           // .ini, .cfg: -config, only with command
)

// KindOf returns the kind of the file name.
func KindOf(name string) Kind {
	switch strings.ToLower(path.Ext(name)) {
	case ".zip":
		return KindArchive
	case ".wad", ".pk3", ".pk7":
		return KindResource
	case ".deh":
		return KindDeh
	case ".bex":
		return KindBex
	case ".ini", ".cfg":
		return KindConfig
	}
	return KindUnsupported
}

// Name is the name of the file the URL points at, or "" when the URL names none, as in magnets.
func (f File) Name() string {
	if f.FileName != "" {
		return f.FileName
	}
	u, err := url.Parse(f.URL)
	if err != nil || u.Path == "" {
		return ""
	}
	return path.Base(u.Path)
}

// Signature identifies what this source installs, and is there to tell whether the YAML changed
// with respect to what is already on the disk. For torrents, which have no single hash, it is the
// sequence of the hashes of the entries.
func (f File) Signature() string {
	if f.SHA256 != "" {
		return f.SHA256
	}
	var b strings.Builder
	for _, e := range f.Load {
		b.WriteString(e.SHA256)
		b.WriteByte(',')
	}
	return b.String()
}

// IsTorrent says whether the source is a torrent, which holds many files and has no single
// artefact to check: the identity comes from the infohash, the integrity from the hashes of the
// individual entries.
func (f File) IsTorrent() bool {
	u, err := url.Parse(f.URL)
	return err == nil && u.Scheme == "magnet"
}

// NewID generates the id of a new game: 12 random hexadecimal characters.
func NewID() string {
	b := make([]byte, 6)
	rand.Read(b) // since Go 1.24 crypto/rand.Read returns no error
	return hex.EncodeToString(b)
}

// Parse reads a single game from r. Unknown fields are an error.
func Parse(r io.Reader) (Game, error) {
	dec := yaml.NewDecoder(r)
	dec.KnownFields(true)

	var g Game
	if err := dec.Decode(&g); err != nil {
		if errors.Is(err, io.EOF) {
			return Game{}, errors.New("empty file")
		}
		return Game{}, err
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return Game{}, errors.New("the file must hold a single YAML document")
	}
	return g, nil
}

// Installed is a file installed under games/<id>/files/.
type Installed struct {
	Path string // path relative to files/, with '/' as the separator
	Kind Kind
}

// InstalledFiles returns the files the game installs, in the order of the YAML. Each file ends up
// in `files/<dir>/<name>`: out of the archives only the entries in `load` are extracted, saved
// under their name alone inside the `dir` of their entry. Validation guarantees the paths are
// unique. In the short form this is also the load order. Only to be called on valid games.
func (g Game) InstalledFiles() []Installed {
	var res []Installed
	for _, f := range g.Files {
		for _, name := range f.loadedNames() {
			rel := path.Join(f.Dir, path.Base(name))
			res = append(res, Installed{Path: rel, Kind: KindOf(rel)})
		}
	}
	return res
}

// allowsDuplicates says whether the command line passes -allowduplicates to the engine.
func (g Game) allowsDuplicates() bool {
	for _, group := range g.Command {
		if len(group) > 0 && strings.EqualFold(group[0], "-allowduplicates") {
			return true
		}
	}
	return false
}

// IWADKey returns the standard IWAD the game asks for, or "" when the game brings its own.
func (g Game) IWADKey() string {
	if len(g.Command) == 0 {
		return g.IWAD
	}
	for _, group := range g.Command {
		if len(group) == 2 && group[0] == "-iwad" {
			if _, ok := IWADs[group[1]]; ok {
				return group[1]
			}
		}
	}
	return ""
}

// Validate checks the game and returns every problem found, joined into a single error.
func (g Game) Validate() error {
	var errs []error
	fail := func(format string, a ...any) {
		errs = append(errs, fmt.Errorf(format, a...))
	}

	switch {
	case g.ID == "":
		fail("id: required")
	case !idRe.MatchString(g.ID):
		fail("id %q: 12 lowercase hexadecimal characters are needed, generated with `broom newid`", g.ID)
	}
	if strings.TrimSpace(g.Name) == "" {
		fail("name: required")
	}

	// files may be missing: a game played with the shared IWAD alone, such as Freedoom, has
	// nothing to download. In that case the command line cannot name any file.
	installed := map[string]string{} // lowercase relative path -> entry that installs it
	var order []string               // relative paths, in the order of the YAML
	bases := map[string]string{}     // lowercase file name -> relative path, only for loaded files
	duplicatesOK := g.allowsDuplicates()
	for i, f := range g.Files {
		where := fmt.Sprintf("files[%d]", i)
		for _, err := range f.validate() {
			errs = append(errs, fmt.Errorf("%s: %w", where, err))
		}
		for _, name := range f.loadedNames() {
			base := path.Base(name)
			rel := path.Join(f.Dir, base)
			if slices.Contains(engineFiles, strings.ToLower(base)) {
				fail("%s: %q is an engine file: UZDoom uses its own, it must not be loaded", where, base)
				continue
			}
			key := strings.ToLower(rel)
			if prev, dup := installed[key]; dup {
				fail("%s: %q is already installed by %s: use `dir` to keep them apart", where, rel, prev)
				continue
			}
			installed[key] = where
			order = append(order, rel)

			// The engine drops files with the same name even when they sit in different
			// directories, so `dir` alone is not enough: -allowduplicates is needed.
			if k := KindOf(base); k == KindResource || k == KindDeh || k == KindBex {
				b := strings.ToLower(base)
				prev, dup := bases[b]
				switch {
				case dup && !duplicatesOK:
					fail("%s: %q is named like %q: the engine would load only one of them, -allowduplicates is needed", where, rel, prev)
				case !dup:
					bases[b] = rel
				}
			}
		}
	}

	if len(g.Command) > 0 {
		if g.IWAD != "" || g.IWADFile != "" {
			fail("command: cannot be used together with iwad or iwad_file, the IWAD goes in a -iwad entry")
		}
		if !g.Launch.empty() {
			fail("command: cannot be used together with launch, the options go into command")
		}
		g.validateCommand(installed, order, fail)
		return errors.Join(errs...)
	}

	switch {
	case g.IWAD == "" && g.IWADFile == "":
		fail("iwad: required (or iwad_file when the IWAD is a file of the game, or command)")
	case g.IWADFile != "" && len(g.Files) == 0:
		fail("iwad_file %q: with no files the game has no IWAD of its own, use iwad", g.IWADFile)
	case g.IWAD != "" && g.IWADFile != "":
		fail("iwad and iwad_file: use only one")
	case g.IWAD != "":
		if _, ok := IWADs[g.IWAD]; !ok {
			fail("iwad %q: allowed values: %s", g.IWAD, strings.Join(slices.Sorted(maps.Keys(IWADs)), ", "))
		}
	}
	if g.IWADFile != "" && g.IWAD == "" {
		if KindOf(g.IWADFile) != KindResource {
			fail("iwad_file %q: must be a .wad, .pk3 or .pk7", g.IWADFile)
		} else if _, ok := installed[strings.ToLower(g.IWADFile)]; !ok {
			fail("iwad_file %q: must be one of the game's files, with the path relative to files/ when it has a dir", g.IWADFile)
		}
	}
	for _, name := range order {
		if KindOf(name) == KindConfig {
			fail("files: %q is a configuration: it is used only with command and -config", name)
		}
	}

	if g.Launch.Skill != 0 && (g.Launch.Skill < 1 || g.Launch.Skill > 5) {
		fail("launch.skill %d: allowed values 1-5", g.Launch.Skill)
	}
	if strings.ContainsFunc(g.Launch.Map, unicode.IsSpace) {
		fail("launch.map %q: cannot hold spaces", g.Launch.Map)
	}
	for i, arg := range g.Launch.Args {
		switch {
		case strings.TrimSpace(arg) == "":
			fail("launch.args[%d]: empty argument", i)
		case slices.ContainsFunc(managedArgs, func(m string) bool { return strings.EqualFold(m, arg) }):
			fail("launch.args[%d]: %s is managed by broom, use the YAML fields or command", i, arg)
		}
	}

	return errors.Join(errs...)
}

// validateCommand checks the explicit command line: installed and order describe the files the
// game installs.
func (g Game) validateCommand(installed map[string]string, order []string, fail func(string, ...any)) {
	used := map[string]bool{}
	iwads := 0

	for i, group := range g.Command {
		where := fmt.Sprintf("command[%d]", i)
		if len(group) == 0 {
			fail("%s: empty entry", where)
			continue
		}
		opt, values := group[0], group[1:]
		if !strings.HasPrefix(opt, "-") && !strings.HasPrefix(opt, "+") {
			fail("%s: %q is not an option: every entry is [option, value, ...]", where, opt)
			continue
		}
		if slices.ContainsFunc(ownArgs, func(o string) bool { return strings.EqualFold(o, opt) }) {
			fail("%s: %s is managed by broom", where, opt)
			continue
		}

		switch opt {
		case "-iwad":
			iwads++
			if len(values) != 1 {
				fail("%s: -iwad wants a single value", where)
				continue
			}
			v := values[0]
			if _, ok := IWADs[v]; ok {
				continue
			}
			if _, ok := installed[strings.ToLower(v)]; !ok {
				fail("%s: %q is not a standard IWAD (%s) nor a file of the game", where, v, strings.Join(slices.Sorted(maps.Keys(IWADs)), ", "))
				continue
			}
			used[strings.ToLower(v)] = true
			if KindOf(v) != KindResource {
				fail("%s: %q cannot act as an IWAD: a .wad, .pk3 or .pk7 is needed", where, v)
			}
		case "-file", "-deh", "-bex", "-config":
			if len(values) == 0 {
				fail("%s: %s wants at least one file", where, opt)
				continue
			}
			if opt == "-config" && len(values) != 1 {
				fail("%s: -config wants a single file", where)
				continue
			}
			for _, v := range values {
				key := strings.ToLower(v)
				if _, ok := installed[key]; !ok {
					fail("%s: %q is not among the game's files", where, v)
					continue
				}
				if used[key] {
					fail("%s: %q used more than once", where, v)
				}
				used[key] = true
				if !kindAllowed(opt, KindOf(v)) {
					fail("%s: %s does not accept %q", where, opt, v)
				}
			}
		default:
			for _, v := range values {
				if strings.TrimSpace(v) == "" {
					fail("%s: empty value", where)
				}
			}
		}
	}

	if iwads != 1 {
		fail("command: exactly one -iwad entry is needed, found %d", iwads)
	}
	for _, name := range order {
		if !used[strings.ToLower(name)] {
			fail("files: %q is not used by command", name)
		}
	}
}

// kindAllowed says whether option opt accepts a file of kind k.
func kindAllowed(opt string, k Kind) bool {
	switch opt {
	case "-file":
		return k == KindResource
	case "-deh", "-bex":
		return k == KindDeh || k == KindBex
	case "-config":
		return k == KindConfig
	}
	return true
}

func (f File) validate() []error {
	var errs []error

	if err := validateDir(f.Dir); err != nil {
		errs = append(errs, fmt.Errorf("dir: %w", err))
	}

	u, urlErr := url.Parse(f.URL)
	if urlErr == nil && u.Scheme == "magnet" {
		return append(errs, f.validateTorrent(u)...)
	}

	switch {
	case f.URL == "":
		errs = append(errs, errors.New("url: required"))
	case urlErr != nil:
		errs = append(errs, fmt.Errorf("url: %w", urlErr))
	case u.Scheme == "file":
		if u.Host != "" || !path.IsAbs(u.Path) {
			errs = append(errs, fmt.Errorf("url %q: a file:// URL must have an absolute path (file:///path)", f.URL))
		}
	case (u.Scheme != "https" && u.Scheme != "http") || u.Host == "":
		errs = append(errs, fmt.Errorf("url %q: must be a full http or https address, or file:///path", f.URL))
	}

	switch {
	case f.SHA256 == "":
		errs = append(errs, errors.New("sha256: required"))
	case !sha256Re.MatchString(f.SHA256):
		errs = append(errs, errors.New("sha256: 64 lowercase hexadecimal characters are needed"))
	}

	if f.FileName != "" {
		if err := validateFileName(f.FileName); err != nil {
			errs = append(errs, fmt.Errorf("name: %w", err))
		}
	}

	if f.URL == "" || urlErr != nil {
		return errs // the kind of the file cannot be worked out
	}
	name := f.Name()
	switch KindOf(name) {
	case KindArchive:
		if len(f.Load) == 0 {
			errs = append(errs, fmt.Errorf("load: required because %q is an archive", name))
		}
		for i, entry := range f.Load {
			if err := validateEntry(entry.Path); err != nil {
				errs = append(errs, fmt.Errorf("load[%d]: %w", i, err))
			}
			// The per-entry hash is optional here: the archive already has its own.
			if entry.SHA256 != "" && !sha256Re.MatchString(entry.SHA256) {
				errs = append(errs, fmt.Errorf("load[%d]: sha256: 64 lowercase hexadecimal characters are needed", i))
			}
		}
	case KindUnsupported:
		const allowed = "allowed: .zip, .wad, .pk3, .pk7, .deh, .bex, .ini, .cfg"
		if f.FileName == "" {
			// The usual cause is a URL that ends in an identifier rather than in the file, so the
			// way out is named here: the error is where somebody writing a catalogue entry looks.
			errs = append(errs, fmt.Errorf("url: the kind of %q is not supported (%s); when the URL does not end in the file, say what it is with name:", name, allowed))
			break
		}
		errs = append(errs, fmt.Errorf("name: the kind of %q is not supported (%s)", name, allowed))
	default:
		if len(f.Load) > 0 {
			errs = append(errs, fmt.Errorf("load: not allowed, %q is not an archive", name))
		}
	}
	return errs
}

// validateFileName checks the name given to a downloaded file. That name becomes a path component
// under files/, so it has to be a bare file name and nothing else: a separator in it would either
// take the file out of that directory or quietly make subdirectories, which is what dir: is for.
// safeJoin catches the same thing again when installing — this is the first of the two, and the
// one that reports it as a mistake in the catalogue rather than as a failure halfway through.
func validateFileName(name string) error {
	switch {
	case strings.TrimSpace(name) == "":
		return errors.New("a file name is needed")
	case strings.ContainsAny(name, `/\`):
		return fmt.Errorf("%q: a plain file name is needed, with no directories in it; that is what dir: is for", name)
	case name == "." || name == "..":
		return fmt.Errorf("%q: not a file name", name)
	case strings.ContainsFunc(name, unicode.IsControl):
		return fmt.Errorf("%q: holds control characters", name)
	}
	return nil
}

// loadedNames returns the files the game installs from this source.
func (f File) loadedNames() []string {
	var names []string
	if f.IsTorrent() || KindOf(f.Name()) == KindArchive {
		for _, entry := range f.Load {
			names = append(names, entry.Path)
		}
	} else {
		names = []string{f.Name()}
	}
	return slices.DeleteFunc(names, func(n string) bool { return n == "" })
}

// validateTorrent checks a torrent source: the infohash sits in the magnet, so here every file
// picked out is required to carry its own sha256. One torrent can serve many games, and each of
// them takes only the files it needs.
func (f File) validateTorrent(u *url.URL) []error {
	var errs []error

	xt := u.Query().Get("xt")
	if !strings.HasPrefix(xt, "urn:btih:") && !strings.HasPrefix(xt, "urn:btmh:") {
		errs = append(errs, fmt.Errorf("url %q: a magnet must have xt=urn:btih: (or urn:btmh:)", f.URL))
	}
	if f.SHA256 != "" {
		errs = append(errs, errors.New("sha256: a torrent has no single archive to check, the hash goes on every load entry"))
	}
	if len(f.Load) == 0 {
		errs = append(errs, errors.New("load: required, it says which files to take from the torrent"))
	}
	for i, entry := range f.Load {
		if err := validateEntry(entry.Path); err != nil {
			errs = append(errs, fmt.Errorf("load[%d]: %w", i, err))
		}
		if !sha256Re.MatchString(entry.SHA256) {
			errs = append(errs, fmt.Errorf("load[%d]: sha256: required for torrents, 64 lowercase hexadecimal characters", i))
		}
	}
	return errs
}

// validateDir checks the optional subdirectory inside files/.
func validateDir(dir string) error {
	if dir == "" {
		return nil
	}
	clean := path.Clean(dir)
	switch {
	case strings.Contains(dir, `\`):
		return fmt.Errorf("%q: use '/' as the separator", dir)
	case path.IsAbs(dir):
		return fmt.Errorf("%q: a relative path inside files/ is needed", dir)
	case clean == "." || clean == ".." || strings.HasPrefix(clean, "../"):
		return fmt.Errorf("%q: it has to stay inside files/", dir)
	case strings.ContainsFunc(dir, unicode.IsControl):
		return fmt.Errorf("%q: holds control characters", dir)
	}
	return nil
}

// validateEntry checks a path inside an archive ('/' is always the separator).
func validateEntry(entry string) error {
	clean := path.Clean(entry)
	switch {
	case entry == "":
		return errors.New("empty path")
	case strings.Contains(entry, `\`):
		return fmt.Errorf("%q: use '/' as the separator", entry)
	case path.IsAbs(entry) || clean == ".." || strings.HasPrefix(clean, "../"):
		return fmt.Errorf("%q: the path has to stay inside the archive", entry)
	case strings.ContainsFunc(entry, unicode.IsControl):
		return fmt.Errorf("%q: holds control characters", entry)
	}
	if KindOf(entry) == KindUnsupported || KindOf(entry) == KindArchive {
		return fmt.Errorf("%q: this kind cannot be loaded (allowed: .wad, .pk3, .pk7, .deh, .bex, .ini, .cfg)", entry)
	}
	return nil
}

// Problem is a catalogue file that could not be loaded.
type Problem struct {
	Path string
	Err  error
}

// Load reads the .yaml and .yml files in dir (not recursive). It returns the valid games sorted by
// id and the discarded files with the reason. err is set only when dir cannot be read.
func Load(dir string) (games []Game, problems []Problem, err error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}

	seen := map[string]string{} // id -> file
	for _, e := range entries {
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if e.IsDir() || (ext != ".yaml" && ext != ".yml") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		g, err := loadFile(p)
		if err != nil {
			problems = append(problems, Problem{Path: p, Err: err})
			continue
		}
		if prev, dup := seen[g.ID]; dup {
			problems = append(problems, Problem{Path: p, Err: fmt.Errorf("id %q already used in %s", g.ID, prev)})
			continue
		}
		seen[g.ID] = p
		games = append(games, g)
	}

	Sort(games)
	return games, problems, nil
}

// Sort puts the games in alphabetical order by name, the way a person would look for them. The id
// breaks the tie, so that the order does not change between runs when two names are the same.
func Sort(games []Game) {
	slices.SortFunc(games, func(a, b Game) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
}

func loadFile(p string) (Game, error) {
	f, err := os.Open(p)
	if err != nil {
		return Game{}, err
	}
	defer f.Close()

	g, err := Parse(f)
	if err != nil {
		return Game{}, err
	}
	if err := g.Validate(); err != nil {
		return Game{}, err
	}
	g.Source = p
	return g, nil
}
