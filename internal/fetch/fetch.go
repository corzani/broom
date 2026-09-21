// Package fetch installs the games: it takes the files the YAML points at, checks their sha256,
// lays them out in games/<id>/files/ and writes installed.json.
//
// Three transports are supported: file:// for local copies, http and https with resuming, and
// magnet links, from which only the requested files are taken.
package fetch

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"broom/internal/catalog"
	"broom/internal/store"
	"broom/internal/torrent"
)

// ErrNoDownload reports a transport broom does not know how to use.
var ErrNoDownload = errors.New("transport not implemented: only file://, http, https and magnet")

// maxFileSize is the limit for a single file extracted from an archive: it is there against
// archives that expand beyond all measure.
const maxFileSize = 4 << 30 // 4 GiB

// Options tunes the installation.
type Options struct {
	// Cache is the directory of the downloaded archives. When empty the default one is used.
	Cache string
	// Log, when present, receives one line per step: it is there for the TUI and the commands.
	Log func(string)
	// Progress, when present, receives the progress in bytes of the file being worked on.
	// It is called often: whoever receives it must be able to drop the messages in excess.
	Progress func(file string, done, total int64)
	// Seed says whether to share the torrents while broom is open. On exit the sharing stops anyway.
	Seed bool
	// Keep, when present, is asked whether a downloaded archive has to stay in the cache after the
	// installation has put everything in its place. Without it nothing stays: the download was a
	// temporary file and is thrown away. See KeepShared.
	Keep func(sha256 string) bool
}

func (o Options) log(format string, a ...any) {
	if o.Log != nil {
		o.Log(fmt.Sprintf(format, a...))
	}
}

// progress notifies whoever is following the progress, if anybody is.
func (o Options) progress(file string, done, total int64) {
	if o.Progress != nil {
		o.Progress(file, done, total)
	}
}

// counter counts the bytes written and notifies whoever is watching.
type counter struct {
	w           io.Writer
	file        string
	done, total int64
	report      func(file string, done, total int64)
}

func (c *counter) Write(b []byte) (int, error) {
	n, err := c.w.Write(b)
	c.done += int64(n)
	if c.report != nil {
		c.report(c.file, c.done, c.total)
	}
	return n, err
}

// tracked wraps w in a counter, if anybody is following the progress.
func (o Options) tracked(w io.Writer, file string, total int64) io.Writer {
	if o.Progress == nil {
		return w
	}
	return &counter{w: w, file: file, total: total, report: o.Progress}
}

// Install installs g, replacing any previous installation. The work happens in a staging
// directory: if anything goes wrong, what was there before stays untouched. g must be a valid game.
func Install(ctx context.Context, g catalog.Game, l store.Layout, opts Options) error {
	if opts.Cache == "" {
		dir, err := store.DownloadsDir()
		if err != nil {
			return err
		}
		opts.Cache = dir
	}

	// If the installation is interrupted, the game must not look ready.
	if err := os.Remove(l.StateFile(g.ID)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	stage := filepath.Join(l.Game(g.ID), "files.tmp")
	if err := os.RemoveAll(stage); err != nil {
		return err
	}
	if err := os.MkdirAll(stage, 0o755); err != nil {
		return err
	}
	defer os.RemoveAll(stage)

	var installed []string
	// The downloads that ended up as a hard link in the game directory rather than as a copy of
	// their own. Keeping those in the cache takes no space at all, so they are not swept.
	linked := map[string]bool{}
	sources := make([]string, 0, len(g.Files))
	for _, f := range g.Files {
		var names []string
		if f.IsTorrent() {
			names, err := placeTorrent(ctx, f, stage, opts)
			if err != nil {
				return err
			}
			installed = append(installed, names...)
			sources = append(sources, f.Signature())
			continue
		}

		src, verified, err := resolveSource(ctx, f, opts)
		if err != nil {
			return err
		}
		// What comes off the network was already checked on the way down: it is not read twice.
		if !verified {
			opts.log("checking %s", f.Name())
			if err := verify(src, f.SHA256); err != nil {
				return err
			}
		}

		names, wasLinked, err := place(f, src, stage, opts)
		if err != nil {
			return err
		}
		if wasLinked {
			linked[f.SHA256] = true
		}
		installed = append(installed, names...)
		sources = append(sources, f.Signature())
	}

	if err := swap(stage, l.Files(g.ID)); err != nil {
		return err
	}
	if err := seedConfig(g, l, opts); err != nil {
		return err
	}
	if err := l.WriteState(g.ID, store.State{Sources: sources, Files: installed}); err != nil {
		return err
	}
	sweep(g, opts, linked)
	return nil
}

// sweep throws away the downloads the installation no longer needs. The archive was only ever the
// means: once its files are in files/ it is a second copy of the game sitting on the disk, and for
// a package like Ashes Standalone that is 666 MiB of it.
//
// It runs only after the state has been written, that is only when the installation went through.
// A download that is still there after a failure is what makes the next attempt resume instead of
// starting over.
//
// Only what broom itself put in the cache is touched, and the two exceptions are the whole point
// of doing this by hand rather than deleting the source that was just used:
//
//   - a file:// source is one of the user's own files, and resolveSource hands back its real path.
//     Deleting that would be deleting their data.
//   - the torrents live in a directory of their own that the client owns, and they may still be
//     seeding. Stopping and removing those is a different decision.
func sweep(g catalog.Game, opts Options, linked map[string]bool) {
	seen := map[string]bool{}
	for _, f := range g.Files {
		if f.IsTorrent() || f.SHA256 == "" || seen[f.SHA256] {
			continue
		}
		if !fromCache(f) {
			continue // it never went through the cache, and it is not broom's to delete
		}
		seen[f.SHA256] = true

		// A download that went in as a hard link is the same bytes as the installed file. Throwing
		// it away would free nothing and would only lose the knowledge that broom already has it.
		if linked[f.SHA256] {
			opts.log("keeping %s in the cache: it is the installed file, under another name", f.Name())
			continue
		}
		if opts.Keep != nil && opts.Keep(f.SHA256) {
			opts.log("keeping %s in the cache: another game still needs it", f.Name())
			continue
		}
		switch err := os.Remove(filepath.Join(opts.Cache, f.SHA256)); {
		case err == nil:
			opts.log("removed %s from the cache", f.Name())
		case !errors.Is(err, os.ErrNotExist):
			// Not a reason to fail: the game is installed and works. It is said out loud so that
			// a cache that keeps filling up does not do it silently.
			opts.log("%s stays in the cache: %v", f.Name(), err)
		}
	}
}

// KeepShared is the policy the commands and the TUI use: an archive stays in the cache while some
// other game that is not installed yet still needs it, and goes as soon as nobody does.
//
// That is what makes the three Ashes episodes cost one download of their 666 MiB package instead
// of three, whatever order they are installed in, and still leaves nothing behind once the last of
// them is in. A game installed on its own, like The Adventures of Square, has its archive deleted
// straight away.
func KeepShared(games []catalog.Game, l store.Layout) func(string) bool {
	return func(sha string) bool {
		for _, g := range games {
			// The game just installed is Installed by now, so it does not keep its own archive.
			if l.InstallState(g) == store.Installed {
				continue
			}
			for _, f := range g.Files {
				if f.SHA256 == sha {
					return true
				}
			}
		}
		return false
	}
}

// Verify checks an installation that has already been made: that all the files are there, and that
// the ones copied as they are still have their sha256. Of the files extracted from an archive only
// the presence can be checked, because the YAML carries the hash of the archive, not of the single
// pieces. It returns all the problems found together.
func Verify(g catalog.Game, l store.Layout, opts Options) error {
	if state := l.InstallState(g); state != store.Installed {
		return fmt.Errorf("%s: %s", g.ID, state)
	}

	// Relative path -> expected sha256, only for the files not extracted from archives.
	expected := map[string]string{}
	for _, f := range g.Files {
		if !f.IsTorrent() && catalog.KindOf(f.Name()) != catalog.KindArchive {
			expected[path.Join(f.Dir, f.Name())] = f.SHA256
			continue
		}
		// Out of the sources holding many files, whatever carries its own hash can be checked.
		for _, entry := range f.Load {
			if entry.SHA256 != "" {
				expected[path.Join(f.Dir, path.Base(entry.Path))] = entry.SHA256
			}
		}
	}

	var errs []error
	for _, f := range g.InstalledFiles() {
		p := filepath.Join(l.Files(g.ID), filepath.FromSlash(f.Path))
		sha, ok := expected[f.Path]
		if !ok {
			opts.log("present %s", f.Path)
			if _, err := os.Stat(p); err != nil {
				errs = append(errs, err)
			}
			continue
		}
		opts.log("checking %s", f.Path)
		if err := verify(p, sha); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// resolveSource returns the local path of the file, downloading it when needed. verified says
// whether the sha256 was already checked during the download.
//
// A download goes into the cache under its sha256, so two games using the same package fetch it
// once and an interrupted attempt resumes instead of starting over. It does not stay there: see
// sweep, which throws it away once the installation has put its files in place.
func resolveSource(ctx context.Context, f catalog.File, opts Options) (local string, verified bool, err error) {
	u, err := url.Parse(f.URL)
	if err != nil {
		return "", false, fmt.Errorf("url %q: %w", f.URL, err)
	}

	switch u.Scheme {
	case "file":
		return filepath.FromSlash(u.Path), false, nil

	case "http", "https":
		dst := filepath.Join(opts.Cache, f.SHA256)
		if _, err := os.Stat(dst); err == nil {
			opts.log("%s is already in the cache", f.Name())
			return dst, true, nil
		}
		opts.log("downloading %s", f.Name())
		if err := Download(ctx, f.URL, dst, f.SHA256, f.Name(), opts); err != nil {
			return "", false, err
		}
		return dst, true, nil
	}
	return "", false, fmt.Errorf("%s: %w", f.URL, ErrNoDownload)
}

// shaError says that a file does not match its sha256. It is a type and not just any error because
// the caller has to be able to tell it apart: out of a torrent, wrong content may mean the cache
// needs rechecking, and in that case it is worth retrying instead of giving up.
type shaError struct{ path, got, want string }

func (e shaError) Error() string {
	return fmt.Sprintf("%s: sha256 %s, want %s", e.path, e.got, e.want)
}

// verify checks the sha256 of the file.
func verify(p, want string) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return shaError{path: p, got: got, want: want}
	}
	return nil
}

// place puts the file into the staging directory and returns the installed paths, relative to
// files/.
func place(f catalog.File, src, stage string, opts Options) (names []string, linked bool, err error) {
	if catalog.KindOf(f.Name()) == catalog.KindArchive {
		// What comes out of an archive is not the archive: the two cannot share anything on the
		// disk, so an extracted file is always a second copy of those bytes.
		names, err = extract(f, src, stage, opts)
		return names, false, err
	}

	rel := path.Join(f.Dir, f.Name())
	dst, err := safeJoin(stage, rel)
	if err != nil {
		return nil, false, err
	}
	if !fromCache(f) {
		// Not broom's file to link: see fromCache.
		opts.log("copying %s", rel)
		return []string{rel}, false, copyFile(src, dst, opts, rel)
	}
	linked, err = linkOrCopy(src, dst, opts, rel)
	if err != nil {
		return nil, false, err
	}
	return []string{rel}, linked, nil
}

// fromCache says whether the file about to be installed is one broom downloaded itself, and so one
// it owns: it landed in the cache under its sha256, broom is the only thing that writes there, and
// what it writes goes through a ".part" and a rename.
//
// A file:// source is the user's, and that is the whole difference. Linking one would make the
// installed game and their file the same bytes on the disk, so rewriting theirs in place — an
// editor, a new version saved over the old one — would change an installed game behind broom's
// back, and the sha256 it checked at installation would no longer mean anything. Those are copied.
// The same line decides what sweep may delete, for the same reason.
func fromCache(f catalog.File) bool {
	u, err := url.Parse(f.URL)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https")
}

// linkOrCopy puts the file where the game needs it, as a hard link when it can. The cache and the
// game directories are usually on the same filesystem, and then the file is on the disk once under
// two names instead of twice.
//
// That is what makes keeping a download worth nothing: broom remembers it has the file without
// paying for it. It falls back to copying across filesystems, or where links are not available,
// and says which of the two it did, because a copy does cost.
//
// Nothing writes to these files. The engine only reads what it is handed, downloads land on a
// ".part" and are renamed into place — a rename moves a name, it does not touch the bytes another
// name still points at — and the one file the user does edit, config.ini, is made with copyFile
// for exactly this reason.
func linkOrCopy(src, dst string, opts Options, label string) (linked bool, err error) {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return false, err
	}
	if err := os.Remove(dst); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if err := os.Link(src, dst); err == nil {
		opts.log("linking %s", label)
		return true, nil
	}
	opts.log("copying %s", label)
	return false, copyFile(src, dst, opts, label)
}

// placeTorrent takes the requested files out of the torrent and puts them into the staging
// directory. The torrent stays in the cache: another game picking from the same one does not
// download it again.
//
// The cache can lie, though. The client keeps the completion state in a database of its own, and
// if the bytes on disk are no longer there it carries on saying "complete": zeros would be copied.
// It really happens, and it was measured with the two Freedooms in the same torrent: after
// installing the second one, all that was left of the first in the cache was the piece straddling
// the two files, and the reinstallation failed in a tenth of a second with the wrong sha256. So if
// the hash does not add up, the torrent is rechecked piece by piece and retried exactly once: that
// way the client notices what is really missing and downloads it again, instead of trusting its
// own database.
func placeTorrent(ctx context.Context, f catalog.File, stage string, opts Options) ([]string, error) {
	installed, err := fetchFromTorrent(ctx, f, stage, opts, false)

	var sha shaError
	if errors.As(err, &sha) {
		opts.log("%s does not match: rechecking the cached data", filepath.Base(sha.path))
		return fetchFromTorrent(ctx, f, stage, opts, true)
	}
	return installed, err
}

// fetchFromTorrent is a single attempt. With recheck the client goes over the data it already has
// in the cache, piece by piece, before considering it good.
func fetchFromTorrent(ctx context.Context, f catalog.File, stage string, opts Options, recheck bool) ([]string, error) {
	wanted := make([]string, 0, len(f.Load))
	for _, e := range f.Load {
		wanted = append(wanted, e.Path)
	}

	dataDir, found, err := torrent.Fetch(ctx, f.URL, wanted, opts.Cache, torrent.Options{
		Log:      opts.Log,
		Progress: opts.Progress,
		Seed:     opts.Seed,
		Verify:   recheck,
	})
	if err != nil {
		return nil, err
	}

	var installed []string
	for i, e := range f.Load {
		// The real path found in the torrent is what gets read, but the file is installed under
		// the name written in the YAML, which is the one the game refers to on its command line.
		rel := path.Join(f.Dir, path.Base(e.Path))
		dst, err := safeJoin(stage, rel)
		if err != nil {
			return nil, err
		}
		if _, err := linkOrCopy(filepath.Join(dataDir, filepath.FromSlash(found[i])), dst, opts, rel); err != nil {
			return nil, err
		}
		if err := verify(dst, e.SHA256); err != nil {
			return nil, err
		}
		installed = append(installed, rel)
	}
	return installed, nil
}

// extract pulls out of the archive only the entries listed in load, each one under its own name
// inside the dir of its entry.
func extract(f catalog.File, src, stage string, opts Options) ([]string, error) {
	r, err := zip.OpenReader(src)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", src, err)
	}
	defer r.Close()

	var installed []string
	for _, entry := range f.Load {
		zf := findEntry(r.File, entry.Path)
		switch {
		case zf == nil:
			return nil, fmt.Errorf("%s: %q is not in the archive", f.Name(), entry.Path)
		case !zf.Mode().IsRegular():
			return nil, fmt.Errorf("%s: %q is not a regular file", f.Name(), entry.Path)
		case zf.UncompressedSize64 > maxFileSize:
			return nil, fmt.Errorf("%s: %q is too large (%d bytes)", f.Name(), entry.Path, zf.UncompressedSize64)
		}

		rel := path.Join(f.Dir, path.Base(entry.Path))
		dst, err := safeJoin(stage, rel)
		if err != nil {
			return nil, err
		}
		opts.log("extracting %s", rel)
		if err := extractOne(zf, dst, opts, rel); err != nil {
			return nil, fmt.Errorf("%s: %q: %w", f.Name(), entry.Path, err)
		}
		// When the entry carries its own hash, that is checked too, not just the archive.
		if entry.SHA256 != "" {
			if err := verify(dst, entry.SHA256); err != nil {
				return nil, err
			}
		}
		installed = append(installed, rel)
	}
	return installed, nil
}

// findEntry looks the entry up in the archive: by exact name first, then ignoring case, because
// Doom archives are full of uppercase names.
func findEntry(files []*zip.File, name string) *zip.File {
	for _, zf := range files {
		if zf.Name == name {
			return zf
		}
	}
	for _, zf := range files {
		if strings.EqualFold(zf.Name, name) {
			return zf
		}
	}
	return nil
}

func extractOne(zf *zip.File, dst string, opts Options, label string) error {
	in, err := zf.Open()
	if err != nil {
		return err
	}
	defer in.Close()

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	// One byte past the limit: if it arrives, the archive was declaring the wrong size.
	n, err := io.Copy(opts.tracked(out, label, int64(zf.UncompressedSize64)), io.LimitReader(in, maxFileSize+1))
	if err != nil {
		out.Close()
		return err
	}
	if n > maxFileSize {
		out.Close()
		return errors.New("the extracted file goes over the size limit")
	}
	return out.Close()
}

// swap replaces final with stage, keeping the old installation aside until the replacement has
// succeeded.
func swap(stage, final string) error {
	old := final + ".old"
	if err := os.RemoveAll(old); err != nil {
		return err
	}
	if _, err := os.Stat(final); err == nil {
		if err := os.Rename(final, old); err != nil {
			return err
		}
	}
	if err := os.Rename(stage, final); err != nil {
		os.Rename(old, final) // put back what was there
		return err
	}
	return os.RemoveAll(old)
}

// seedConfig copies the configuration shipped with the game into config.ini, but only the first
// time: the engine writes into it and the user's changes have to survive the updates.
func seedConfig(g catalog.Game, l store.Layout, opts Options) error {
	name := configName(g)
	if name == "" {
		return nil
	}
	dst := l.Config(g.ID)
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	src, err := safeJoin(l.Files(g.ID), name)
	if err != nil {
		return err
	}
	opts.log("preparing config.ini from %s", name)
	return copyFile(src, dst, opts, "config.ini")
}

// configName returns the file pointed at by -config, "" when the game does not use one.
func configName(g catalog.Game) string {
	for _, group := range g.Command {
		if len(group) == 2 && group[0] == "-config" {
			return group[1]
		}
	}
	return ""
}

// safeJoin joins root and a relative path, making sure it does not escape root. An absolute path is
// rejected instead of being appended to the root: it would end up inside anyway, but it is a sign
// that something upstream did not validate what it was supposed to.
func safeJoin(root, rel string) (string, error) {
	if filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") {
		return "", fmt.Errorf("absolute path not allowed: %s", rel)
	}
	clean := filepath.Clean(filepath.Join(root, filepath.FromSlash(rel)))
	base := filepath.Clean(root)
	if clean != base && !strings.HasPrefix(clean, base+string(filepath.Separator)) {
		return "", fmt.Errorf("path outside %s: %s", root, rel)
	}
	return clean, nil
}

// copyFile copies src into dst going through a .part file, so that an interruption does not leave
// a truncated file in the right place.
func copyFile(src, dst string, opts Options, label string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	var total int64
	if info, err := in.Stat(); err == nil {
		total = info.Size()
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp := dst + ".part"
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(opts.tracked(out, label, total), in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}
