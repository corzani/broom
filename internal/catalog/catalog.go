// Package catalog reads and validates the YAML files that describe the games.
package catalog

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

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
	// Cover names a picture among the game's own files, for the games that ship one: the title
	// screen broom reads otherwise is not something every game has.
	Cover string `yaml:"cover"`

	// Source is the YAML file the game was read from.
	Source string `yaml:"-"`
}

// File is a source the game takes one or more files from. The order in Game.Files is the
// installation order.
type File struct {
	URL string `yaml:"url"`
	// FileName is needed when the URL ends in an identifier rather than in the file: the name is
	// what tells broom the kind of the file.
	FileName string `yaml:"name"`
	SHA256   string `yaml:"sha256"` // of the downloaded artefact; absent for torrents
	// Size is optional but not deducible: the sha256 pins the bytes and says nothing about how
	// many, and a store that cannot say it is about to fetch 666 MiB is not a store.
	Size int64       `yaml:"size"`
	Dir  string      `yaml:"dir"` // optional subdirectory inside files/
	Load []LoadEntry `yaml:"load"`
}

// LoadEntry is a file taken from an archive or a torrent: a string when the hash of the source
// covers it, a mapping with its own sha256 when there is no single hash to check.
type LoadEntry struct {
	Path   string `yaml:"path"`
	SHA256 string `yaml:"sha256"`
}

// UnmarshalYAML accepts both spellings and rejects unknown keys.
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

func (l Launch) empty() bool { return l.Skill == 0 && l.Map == "" && len(l.Args) == 0 }

// Command is the explicit form: each entry is an option and its values, [-file, one.pk3, two.pk3].
type Command [][]string

// Numbers and booleans are accepted so [-skill, 4] needs no quotes.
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

// commandFileArgs are the options of `command` whose values are files of the game.
var commandFileArgs = []string{"-iwad", "-file", "-deh", "-bex", "-config", "+exec"}

// refusedArgs are the other engine options and console commands that name a file, to read or to
// write. Nothing a game needs, and a way out of its directory.
var refusedArgs = []string{
	"-exec", "-optfile", "-playdemo", "-timedemo", "-record", "-loadgame", "-errorlog", "-tracefile", "-dumpdisasm", "-xlat",
	"+logfile", "+writeini", "+playdemo", "+timedemo", "+record", "+recordmap", "+load", "+save", "+screenshot", "+pullin", "+savereverbs", "+dir",
}

// engineFiles are what UZDoom loads by itself. The standalone Windows packages ship copies of
// their own GZDoom, which must never be loaded.
var engineFiles = []string{"gzdoom.pk3", "uzdoom.pk3", "game_support.pk3", "game_widescreen_gfx.pk3", "lights.pk3", "brightmaps.pk3"}

var (
	argRe    = regexp.MustCompile(`^[-+][A-Za-z0-9_]+$`)
	numberRe = regexp.MustCompile(`^[-+]?[0-9]*\.?[0-9]+$`)
	idRe     = regexp.MustCompile(`^[0-9a-f]{12}$`)
	sha256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Kind is the type of a file, worked out from its extension.
type Kind int

const (
	KindUnsupported Kind = iota
	KindArchive          // .zip: has to be extracted
	KindResource         // .wad, .pk3, .pk7, .ipk3, .ipk7: -file or -iwad
	KindDeh              // .deh: -deh
	KindBex              // .bex: -bex
	KindConfig           // .ini, .cfg: -config, only with command
	// KindImage never reaches the engine. It is here so a game that ships a cover can install it.
	KindImage
)

// KindOf returns the kind of the file name.
func KindOf(name string) Kind {
	switch strings.ToLower(path.Ext(name)) {
	case ".zip":
		return KindArchive
	case ".wad", ".pk3", ".pk7", ".ipk3", ".ipk7":
		// An .ipk3 is a pk3 whose author is saying it needs no Doom under it; to broom it is a
		// resource like any other.
		return KindResource
	case ".deh":
		return KindDeh
	case ".bex":
		return KindBex
	case ".ini", ".cfg":
		return KindConfig
	case ".png", ".jpg", ".jpeg":
		return KindImage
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

// Signature tells whether the YAML changed with respect to what is on the disk. It is the hash,
// or for torrents the sequence of the entries' hashes.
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

// A torrent has no single artefact to check: identity comes from the infohash, integrity from the
// hashes of the entries.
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

// InstalledFiles returns what the game installs, in the order of the YAML, which in the short
// form is also the load order. Only to be called on valid games.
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
// Download is how many bytes installing the game has to fetch, and whether every one of its files
// said so. Files already in the cache are not deducted: this is what the entry weighs, not what
// this particular machine still has to do, which only the cache can answer.
//
// Two games sharing one archive each report the whole of it. That is right for the question "what
// does this cost me", and wrong for adding the two together — so nothing adds them together.
func (g Game) Download() (bytes int64, complete bool) {
	complete = len(g.Files) > 0
	for _, f := range g.Files {
		if f.Size <= 0 {
			complete = false
			continue
		}
		bytes += f.Size
	}
	return bytes, complete
}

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

// ParseAll reads a catalogue held in one file: several YAML documents separated by "---", one game
// each. It is the shape a published catalogue travels in, where Load's one-file-one-game would
// mean a request per entry.
//
// Unlike Parse it does not stop at the first document, and unlike Load it does not carry on past a
// broken one. A directory of files belongs to the user, who may well have one entry in the middle
// of being written; a downloaded catalogue is published as a whole and is either sound or not to
// be trusted, so a single bad document rejects the lot rather than silently installing a catalogue
// with a hole in it.
func ParseAll(r io.Reader, origin string) ([]Game, error) {
	dec := yaml.NewDecoder(r)
	dec.KnownFields(true)

	var games []Game
	seen := map[string]bool{}
	for i := 0; ; i++ {
		var g Game
		err := dec.Decode(&g)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("entry %d: %w", i+1, err)
		}
		if err := g.Validate(); err != nil {
			return nil, fmt.Errorf("entry %d (%s): %w", i+1, g.Name, err)
		}
		if seen[g.ID] {
			return nil, fmt.Errorf("entry %d: id %q appears twice", i+1, g.ID)
		}
		seen[g.ID] = true
		g.Source = origin
		games = append(games, g)
	}
	Sort(games)
	return games, nil
}
