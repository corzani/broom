package catalog

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"path"
	"slices"
	"strings"
	"unicode"
)

// check gathers every fault rather than stopping at the first: somebody writing an entry wants the
// whole list, not one round trip per mistake.
type check struct{ errs []error }

func (c *check) failf(format string, a ...any) {
	c.errs = append(c.errs, fmt.Errorf(format, a...))
}

func (c *check) add(errs ...error) { c.errs = append(c.errs, errs...) }

func (c *check) err() error { return errors.Join(c.errs...) }

func (g Game) Validate() error {
	c := &check{}
	g.checkIdentity(c)
	installed, order := g.checkFiles(c)
	g.checkCover(c, installed)

	if len(g.Command) > 0 {
		g.checkCommand(c, installed, order)
	} else {
		g.checkShortForm(c, installed, order)
	}
	return c.err()
}

func (g Game) checkIdentity(c *check) {
	switch {
	case g.ID == "":
		c.failf("id: required")
	case !idRe.MatchString(g.ID):
		c.failf("id %q: 12 lowercase hexadecimal characters are needed, generated with `broom newid`", g.ID)
	}
	if strings.TrimSpace(g.Name) == "" {
		c.failf("name: required")
	}
	if g.Cover != "" && KindOf(g.Cover) != KindImage {
		c.failf("cover %q: a .png or .jpg is needed", g.Cover)
	}
}

// checkFiles returns the paths the game installs, by lowercase name and in the order of the YAML.
// Files may be missing: a game played with the shared IWAD alone has nothing to download.
func (g Game) checkFiles(c *check) (installed map[string]string, order []string) {
	installed = map[string]string{}
	bases := map[string]string{}
	duplicatesOK := g.allowsDuplicates()

	for i, f := range g.Files {
		where := fmt.Sprintf("files[%d]", i)
		for _, err := range f.validate() {
			c.add(fmt.Errorf("%s: %w", where, err))
		}
		for _, name := range f.loadedNames() {
			base := path.Base(name)
			rel := path.Join(f.Dir, base)
			if slices.Contains(engineFiles, strings.ToLower(base)) {
				c.failf("%s: %q is an engine file: UZDoom uses its own, it must not be loaded", where, base)
				continue
			}
			key := strings.ToLower(rel)
			if prev, dup := installed[key]; dup {
				c.failf("%s: %q is already installed by %s: use `dir` to keep them apart", where, rel, prev)
				continue
			}
			installed[key] = where
			order = append(order, rel)

			// The engine drops files with the same name even in different directories, so `dir`
			// alone is not enough.
			if k := KindOf(base); k == KindResource || k == KindDeh || k == KindBex {
				b := strings.ToLower(base)
				prev, dup := bases[b]
				switch {
				case dup && !duplicatesOK:
					c.failf("%s: %q is named like %q: the engine would load only one of them, -allowduplicates is needed", where, rel, prev)
				case !dup:
					bases[b] = rel
				}
			}
		}
	}
	return installed, order
}

func (g Game) checkCover(c *check, installed map[string]string) {
	if g.Cover == "" {
		return
	}
	if _, ok := installed[strings.ToLower(g.Cover)]; !ok {
		c.failf("cover %q: not among the game's files", g.Cover)
	}
}

func (g Game) checkCommand(c *check, installed map[string]string, order []string) {
	if g.IWAD != "" || g.IWADFile != "" {
		c.failf("command: cannot be used together with iwad or iwad_file, the IWAD goes in a -iwad entry")
	}
	if !g.Launch.empty() {
		c.failf("command: cannot be used together with launch, the options go into command")
	}

	used := map[string]bool{}
	iwads := 0
	for i, group := range g.Command {
		where := fmt.Sprintf("command[%d]", i)
		switch {
		case len(group) == 0:
			c.failf("%s: empty entry", where)
			continue
		case !strings.HasPrefix(group[0], "-") && !strings.HasPrefix(group[0], "+"):
			c.failf("%s: %q is not an option: every entry is [option, value, ...]", where, group[0])
			continue
		case slices.ContainsFunc(ownArgs, func(o string) bool { return strings.EqualFold(o, group[0]) }):
			c.failf("%s: %s is managed by broom", where, group[0])
			continue
		}

		opt, values := group[0], group[1:]
		if err := validateOption(opt); err != nil {
			c.failf("%s: %w", where, err)
			continue
		}
		switch opt {
		case "-iwad":
			iwads++
			g.checkIWADOption(c, where, values, installed, used)
		case "-file", "-deh", "-bex", "-config", "+exec":
			g.checkFileOption(c, where, opt, values, installed, used)
		default:
			for _, v := range values {
				if err := validateValue(v); err != nil {
					c.failf("%s: %w", where, err)
				}
			}
		}
	}

	if iwads != 1 {
		c.failf("command: exactly one -iwad entry is needed, found %d", iwads)
	}
	for _, name := range order {
		// A picture is never on a command line: one that is installed is installed to be seen.
		if KindOf(name) == KindImage {
			continue
		}
		if !used[strings.ToLower(name)] {
			c.failf("files: %q is not used by command", name)
		}
	}
}

func (g Game) checkIWADOption(c *check, where string, values []string, installed map[string]string, used map[string]bool) {
	if len(values) != 1 {
		c.failf("%s: -iwad wants a single value", where)
		return
	}
	v := values[0]
	if _, ok := IWADs[v]; ok {
		return
	}
	if _, ok := installed[strings.ToLower(v)]; !ok {
		c.failf("%s: %q is not a standard IWAD (%s) nor a file of the game",
			where, v, strings.Join(slices.Sorted(maps.Keys(IWADs)), ", "))
		return
	}
	used[strings.ToLower(v)] = true
	if KindOf(v) != KindResource {
		c.failf("%s: %q cannot act as an IWAD: a .wad, .pk3 or .pk7 is needed", where, v)
	}
}

func (g Game) checkFileOption(c *check, where, opt string, values []string, installed map[string]string, used map[string]bool) {
	if len(values) == 0 {
		c.failf("%s: %s wants at least one file", where, opt)
		return
	}
	if opt == "-config" && len(values) != 1 {
		c.failf("%s: -config wants a single file", where)
		return
	}
	for _, v := range values {
		key := strings.ToLower(v)
		if _, ok := installed[key]; !ok {
			c.failf("%s: %q is not among the game's files", where, v)
			continue
		}
		if used[key] {
			c.failf("%s: %q used more than once", where, v)
		}
		used[key] = true
		if !kindAllowed(opt, KindOf(v)) {
			c.failf("%s: %s does not accept %q", where, opt, v)
		}
	}
}

func (g Game) checkShortForm(c *check, installed map[string]string, order []string) {
	switch {
	case g.IWAD == "" && g.IWADFile == "":
		c.failf("iwad: required (or iwad_file when the IWAD is a file of the game, or command)")
	case g.IWADFile != "" && len(g.Files) == 0:
		c.failf("iwad_file %q: with no files the game has no IWAD of its own, use iwad", g.IWADFile)
	case g.IWAD != "" && g.IWADFile != "":
		c.failf("iwad and iwad_file: use only one")
	case g.IWAD != "":
		if _, ok := IWADs[g.IWAD]; !ok {
			c.failf("iwad %q: allowed values: %s", g.IWAD, strings.Join(slices.Sorted(maps.Keys(IWADs)), ", "))
		}
	}

	if g.IWADFile != "" && g.IWAD == "" {
		if KindOf(g.IWADFile) != KindResource {
			c.failf("iwad_file %q: must be a .wad, .pk3 or .pk7", g.IWADFile)
		} else if _, ok := installed[strings.ToLower(g.IWADFile)]; !ok {
			c.failf("iwad_file %q: must be one of the game's files, with the path relative to files/ when it has a dir", g.IWADFile)
		}
	}
	for _, name := range order {
		if KindOf(name) == KindConfig {
			c.failf("files: %q is a configuration: it is used only with command and -config", name)
		}
	}

	if g.Launch.Skill != 0 && (g.Launch.Skill < 1 || g.Launch.Skill > 5) {
		c.failf("launch.skill %d: allowed values 1-5", g.Launch.Skill)
	}
	if strings.ContainsFunc(g.Launch.Map, unicode.IsSpace) {
		c.failf("launch.map %q: cannot hold spaces", g.Launch.Map)
	} else if g.Launch.Map != "" {
		if err := validateValue(g.Launch.Map); err != nil {
			c.failf("launch.map: %w", err)
		}
	}
	for i, arg := range g.Launch.Args {
		switch {
		case strings.TrimSpace(arg) == "":
			c.failf("launch.args[%d]: empty argument", i)
		case slices.ContainsFunc(managedArgs, func(m string) bool { return strings.EqualFold(m, arg) }):
			c.failf("launch.args[%d]: %s is managed by broom, use the YAML fields or command", i, arg)
		case strings.EqualFold(arg, "+exec"):
			c.failf("launch.args[%d]: +exec names a file of the game, it goes in command", i)
		case isOption(arg):
			if err := validateOption(arg); err != nil {
				c.failf("launch.args[%d]: %w", i, err)
			}
		default:
			if err := validateValue(arg); err != nil {
				c.failf("launch.args[%d]: %w", i, err)
			}
		}
	}
}

func isOption(arg string) bool {
	return (strings.HasPrefix(arg, "-") || strings.HasPrefix(arg, "+")) && !numberRe.MatchString(arg)
}

// validateOption checks the name of an option. The engine ignores case, so a "-FILE" let through as
// an unknown option would load files nobody looked at.
func validateOption(opt string) error {
	if !argRe.MatchString(opt) {
		return fmt.Errorf("%q: an option is - or + and a single word", opt)
	}
	for _, known := range commandFileArgs {
		if strings.EqualFold(known, opt) && known != opt {
			return fmt.Errorf("%s: write it %s", opt, known)
		}
	}
	if slices.ContainsFunc(refusedArgs, func(r string) bool { return strings.EqualFold(r, opt) }) {
		return fmt.Errorf("%s is not allowed: it names a file outside the game's own", opt)
	}
	return nil
}

// validateValue checks a value broom passes on without knowing what it means: it must not be a
// file, another option, or a second console command.
func validateValue(v string) error {
	switch {
	case strings.TrimSpace(v) == "":
		return errors.New("empty value")
	case strings.ContainsAny(v, `/\`) || strings.HasPrefix(v, "~"):
		return fmt.Errorf("%q: paths are not allowed, only files of the game can be named", v)
	case KindOf(v) != KindUnsupported:
		return fmt.Errorf("%q: a file goes in files, and in command after an option that loads it", v)
	case isOption(v):
		return fmt.Errorf("%q: an option goes in an entry of its own", v)
	case strings.Contains(v, ";") || strings.ContainsFunc(v, unicode.IsControl):
		return fmt.Errorf("%q: holds characters the engine's console would act on", v)
	}
	return nil
}

// +exec runs a file of console commands, which is how a game ships the settings its own launcher
// would apply, so it takes the same kind of file as -config.
func kindAllowed(opt string, k Kind) bool {
	switch opt {
	case "-file":
		return k == KindResource
	case "-deh", "-bex":
		return k == KindDeh || k == KindBex
	case "-config", "+exec":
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

	// Absent means "not stated"; negative is a mistake rather than an omission.
	if f.Size < 0 {
		errs = append(errs, errors.New("size: a number of bytes is needed, or nothing at all"))
	}

	if f.FileName != "" {
		if err := validateFileName(f.FileName); err != nil {
			errs = append(errs, fmt.Errorf("name: %w", err))
		}
	}

	if f.URL == "" || urlErr != nil {
		return errs // the kind of the file cannot be worked out
	}
	return append(errs, f.validateKind()...)
}

func (f File) validateKind() []error {
	var errs []error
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
			// Optional: the archive already has its own hash.
			if entry.SHA256 != "" && !sha256Re.MatchString(entry.SHA256) {
				errs = append(errs, fmt.Errorf("load[%d]: sha256: 64 lowercase hexadecimal characters are needed", i))
			}
		}
	case KindUnsupported:
		const allowed = "allowed: .zip, .wad, .pk3, .pk7, .ipk3, .ipk7, .deh, .bex, .ini, .cfg, .png, .jpg"
		if f.FileName == "" {
			// Usually a URL that ends in an identifier rather than in the file, so the way out is
			// named here, where somebody writing an entry will read it.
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

// validateFileName rejects a separator: the name becomes a path component under files/, and one
// with a directory in it would either escape that directory or quietly make subdirectories, which
// is what dir: is for. safeJoin catches it again when installing; this is the one that reports it
// as a mistake in the catalogue rather than as a failure halfway through.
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

// validateTorrent requires a hash on every file taken: the infohash sits in the magnet, and one
// torrent can serve many games that each take only what they need.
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

// validateEntry checks a path inside an archive, where '/' is always the separator.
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
	if k := KindOf(entry); k == KindUnsupported || k == KindArchive {
		return fmt.Errorf("%q: this kind cannot be loaded (allowed: .wad, .pk3, .pk7, .deh, .bex, .ini, .cfg)", entry)
	}
	return nil
}
