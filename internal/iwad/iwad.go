// Package iwad finds the standard IWADs and gathers them into the shared/ directory, so that the
// games do not keep a copy each.
package iwad

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"broom/internal/catalog"
	"broom/internal/fetch"
)

// ErrNotFound says the IWAD is neither in shared/ nor in the directories that were searched.
var ErrNotFound = errors.New("IWAD not found")

// maxDepth limits the search inside game directories, such as the Steam libraries.
const maxDepth = 4

// Free lists the freely distributable IWADs, the ones broom is therefore allowed to download.
// All the others can only be copied from a copy already present on the disk.
var Free = map[string]bool{"freedoom1": true, "freedoom2": true}

// The official Freedoom release the two free IWADs are taken from. The hash of the archive comes
// from the PGP-signed CHECKSUM file that accompanies the release.
const (
	freedoomURL     = "https://github.com/freedoom/freedoom/releases/download/v0.13.0/freedoom-0.13.0.zip"
	freedoomArchive = "3f9b264f3e3ce503b4fb7f6bdcb1f419d93c7b546f4df3e874dd878db9688f59"
)

// Source says where to get a free IWAD: the archive to download and the file inside it.
type Source struct {
	URL           string // official archive
	ArchiveSHA256 string // sha256 of the archive, to check it as it comes down
	Name          string // name of the file inside the archive, in whichever directory
	SHA256        string // sha256 of the extracted file
}

// Sources are the IWADs broom can get by itself. They are checked twice: the archive, whose hash
// is computed during the transfer and compared as soon as it ends, and the extracted wad before it
// goes into shared/, because that is the one actually used.
//
// With a single sha256 over the whole file nothing can be noticed halfway through: that would take
// per-piece hashes, the way BitTorrent does. What it buys is not reading the file a second time
// and not handing wrong bytes to the decompressor.
var Sources = map[string]Source{
	"freedoom1": {
		URL: freedoomURL, ArchiveSHA256: freedoomArchive, Name: "freedoom1.wad",
		SHA256: "7323bcc168c5a45ff10749b339960e98314740a734c30d4b9f3337001f9e703d",
	},
	"freedoom2": {
		URL: freedoomURL, ArchiveSHA256: freedoomArchive, Name: "freedoom2.wad",
		SHA256: "a8772e088847032510d97ba2312406a6998f21cbab44d4ff10696faa9c0ecd4b",
	},
}

// maxIWAD is a safety limit for an IWAD extracted from an archive.
const maxIWAD = 1 << 30 // 1 GiB

// Fetch gets a free IWAD: it downloads the official archive, reusing it from the cache when it is
// already there, and extracts the wad into sharedDir checking its sha256. If the extracted content
// does not add up, the archive is thrown away and the next attempt downloads it again.
func Fetch(ctx context.Context, s Source, sharedDir, cacheDir string, opts fetch.Options) (string, error) {
	// With the hash known the archive sits in the cache under its sha256, like the games' files.
	name := path.Base(s.URL)
	if s.ArchiveSHA256 != "" {
		name = s.ArchiveSHA256
	}
	archive := filepath.Join(cacheDir, name)
	if _, err := os.Stat(archive); err != nil {
		logf(opts, "downloading %s", path.Base(s.URL))
		if err := fetch.Download(ctx, s.URL, archive, s.ArchiveSHA256, path.Base(s.URL), opts); err != nil {
			return "", err
		}
	}

	dst, err := ExtractFromZip(s, archive, sharedDir)
	if err != nil && strings.Contains(err.Error(), "sha256") {
		os.Remove(archive)
		return "", fmt.Errorf("%w (archive discarded, please try again)", err)
	}
	return dst, err
}

// ExtractFromZip pulls the IWAD described by s out of the archive and puts it into sharedDir,
// checking its sha256. The file is looked up by name in any directory of the archive, because the
// Freedoom release puts everything inside a directory named after the version.
func ExtractFromZip(s Source, zipPath, sharedDir string) (string, error) {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", err
	}
	defer r.Close()

	var entry *zip.File
	for _, f := range r.File {
		if strings.EqualFold(path.Base(f.Name), s.Name) {
			entry = f
			break
		}
	}
	switch {
	case entry == nil:
		return "", fmt.Errorf("%s: %q is not in the archive", zipPath, s.Name)
	case !entry.Mode().IsRegular():
		return "", fmt.Errorf("%s: %q is not a regular file", zipPath, entry.Name)
	case entry.UncompressedSize64 > maxIWAD:
		return "", fmt.Errorf("%s: %q is too large (%d bytes)", zipPath, entry.Name, entry.UncompressedSize64)
	}

	if err := os.MkdirAll(sharedDir, 0o755); err != nil {
		return "", err
	}
	dst := filepath.Join(sharedDir, strings.ToLower(s.Name))
	tmp := dst + ".part"
	sha, err := extract(entry, tmp)
	if err != nil {
		os.Remove(tmp)
		return "", err
	}
	if sha != s.SHA256 {
		os.Remove(tmp)
		return "", fmt.Errorf("%s: sha256 %s, want %s", entry.Name, sha, s.SHA256)
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return dst, nil
}

// logf writes a line for whoever is watching, if anybody is.
func logf(opts fetch.Options, format string, a ...any) {
	if opts.Log != nil {
		opts.Log(fmt.Sprintf(format, a...))
	}
}

// extract writes the entry into dst and returns its sha256.
func extract(entry *zip.File, dst string) (string, error) {
	in, err := entry.Open()
	if err != nil {
		return "", err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(out, h), io.LimitReader(in, maxIWAD+1)); err != nil {
		out.Close()
		return "", err
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// SearchDirs returns the directories to look for IWADs in, in search order: first the ones the
// user pointed out, then $DOOMWADDIR, the Steam libraries and the system directories.
func SearchDirs(userDirs []string) []string {
	dirs := slices.Clone(userDirs)
	if d := os.Getenv("DOOMWADDIR"); d != "" {
		dirs = append(dirs, d)
	}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs,
			filepath.Join(home, ".local", "share", "Steam", "steamapps", "common"),
			filepath.Join(home, ".steam", "steam", "steamapps", "common"),
			filepath.Join(home, ".var", "app", "com.valvesoftware.Steam", "data", "Steam", "steamapps", "common"),
		)
	}
	return append(dirs, "/usr/share/doom", "/usr/share/games/doom")
}

// Required returns, sorted and without repetitions, the standard IWADs the games ask for. Games
// that bring their own IWAD do not show up.
func Required(games []catalog.Game) []string {
	set := map[string]bool{}
	for _, g := range games {
		if key := g.IWADKey(); key != "" {
			set[key] = true
		}
	}
	return slices.Sorted(maps.Keys(set))
}

// Status says where a game's IWAD is, or where it can be taken from.
type Status struct {
	Key    string // value of the `iwad` field, e.g. "freedoom2"
	File   string // name of the file being looked for, e.g. "freedoom2.wad"
	Shared string // path inside shared/, when already there
	Source string // a copy found elsewhere on the disk, to import into shared/
}

// Ready says whether the IWAD is already in shared/, ready to use.
func (s Status) Ready() bool { return s.Shared != "" }

// Resolve looks for the IWAD key: first in sharedDir, then in the dirs directories.
func Resolve(key, sharedDir string, dirs []string) (Status, error) {
	file, ok := catalog.IWADs[key]
	if !ok {
		return Status{}, fmt.Errorf("unknown iwad %q", key)
	}
	st := Status{Key: key, File: file}

	if p, err := find(sharedDir, file, 0); err == nil {
		st.Shared = p
		return st, nil
	}
	for _, d := range dirs {
		if p, err := find(d, file, maxDepth); err == nil {
			st.Source = p
			return st, nil
		}
	}
	return st, fmt.Errorf("%w: %s", ErrNotFound, file)
}

// Import copies the local copy pointed at by st into sharedDir, going through a .part file so that
// an interruption does not leave a truncated IWAD. It returns the path inside shared/.
func Import(st Status, sharedDir string) (string, error) {
	if st.Ready() {
		return st.Shared, nil
	}
	if st.Source == "" {
		return "", fmt.Errorf("%w: %s", ErrNotFound, st.File)
	}
	if err := os.MkdirAll(sharedDir, 0o755); err != nil {
		return "", err
	}

	dst := filepath.Join(sharedDir, strings.ToLower(st.File))
	tmp := dst + ".part"
	if err := copyFile(st.Source, tmp); err != nil {
		os.Remove(tmp)
		return "", err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return dst, nil
}

// find looks for name in dir ignoring case, descending at most depth levels. Symbolic links to
// directories are not followed, so as not to go round in circles.
func find(dir, name string, depth int) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}

	var subdirs []string
	for _, e := range entries {
		if e.IsDir() {
			subdirs = append(subdirs, e.Name())
			continue
		}
		if strings.EqualFold(e.Name(), name) {
			return filepath.Join(dir, e.Name()), nil
		}
	}
	if depth > 0 {
		for _, s := range subdirs {
			if p, err := find(filepath.Join(dir, s), name, depth-1); err == nil {
				return p, nil
			}
		}
	}
	return "", fmt.Errorf("%w: %s in %s", ErrNotFound, name, dir)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
