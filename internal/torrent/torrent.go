// Package torrent takes files out of a torrent. A torrent is not a game: it is a source several
// games can share, so it is downloaded once into the cache and each game picks the files it needs
// out of it, without pulling down the rest.
package torrent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	at "github.com/anacrolix/torrent"
)

// Options tunes a download. fetch.Options is not reused because it is fetch that depends on this
// package, not the other way round.
type Options struct {
	Log      func(string)
	Progress func(file string, done, total int64)
	// Seed says whether to keep sharing once finished. It holds for as long as broom is open:
	// on exit CloseAll stops everything, because no process must keep uploading after the user
	// has closed the program.
	Seed bool
	// Config, when present, adjusts the client configuration before it is created: it is there to
	// switch off DHT and trackers when staying isolated is wanted, and for the tests.
	Config func(*at.ClientConfig)
	// Peers are the addresses of known peers to add to the torrent, for instance "127.0.0.1:4200".
	// With no tracker and no DHT it is the only way to find anybody.
	Peers []string
	// Verify makes the client recheck, piece by piece, the data it already finds in the cache,
	// instead of trusting its completion database. It costs a re-read of the disk, so it is only
	// asked for when there is reason to doubt: for example when the copied file does not match its
	// sha256, a sign that the bytes are no longer there even though the client believes they are.
	Verify bool
}

func (o Options) log(format string, a ...any) {
	if o.Log != nil {
		o.Log(fmt.Sprintf(format, a...))
	}
}

// There is a single client for the whole process: it keeps the connections open and, if asked,
// carries on sharing what it has already downloaded.
var (
	mu     sync.Mutex
	client *at.Client
)

// CloseAll closes the client and stops the sharing. It is to be called when broom exits.
func CloseAll() {
	mu.Lock()
	defer mu.Unlock()

	if client != nil {
		client.Close()
		client = nil
	}
}

// open returns the shared client, creating it on first request.
func open(dataDir string, opts Options) (*at.Client, error) {
	mu.Lock()
	defer mu.Unlock()

	if client != nil {
		return client, nil
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}

	cfg := at.NewDefaultClientConfig()
	cfg.DataDir = dataDir
	cfg.Seed = opts.Seed
	cfg.NoUpload = !opts.Seed
	// A random port: the library's default one is fixed, and a single seeder running on the same
	// machine would be enough to stop broom from starting with "address already in use".
	cfg.ListenPort = 0
	if opts.Config != nil {
		opts.Config(cfg)
	}

	c, err := at.NewClient(cfg)
	if err != nil {
		return nil, err
	}
	client = c
	return client, nil
}

// DataDir is the directory the torrent data ends up in, inside the cache.
func DataDir(cacheDir string) string { return filepath.Join(cacheDir, "torrents") }

// Fetch downloads from the torrent only the files listed in wanted, which are paths inside the
// torrent, and returns the data directory and the real paths of the files found, in the same
// order. The real paths are needed because a name inside the torrent may be cased differently
// from the one written in the YAML. If the files are already there, the network is left alone:
// two games picking from the same torrent reuse the same copy.
func Fetch(ctx context.Context, magnet string, wanted []string, cacheDir string, opts Options) (dataDir string, found []string, err error) {
	dataDir = DataDir(cacheDir)
	cl, err := open(dataDir, opts)
	if err != nil {
		return "", nil, err
	}

	t, err := cl.AddMagnet(magnet)
	if err != nil {
		return "", nil, fmt.Errorf("magnet: %w", err)
	}
	// With no tracker and no DHT the peers have to be pointed out: that is the case of a private
	// swarm and of the tests.
	if len(opts.Peers) > 0 {
		t.AddPeers(peerList(opts.Peers))
	}

	opts.log("looking for the torrent metadata")
	select {
	case <-ctx.Done():
		return "", nil, ctx.Err()
	case <-t.GotInfo():
	}

	// This has to come after GotInfo: with no metadata there are no pieces to recheck.
	if opts.Verify {
		opts.log("rechecking the data already in the cache")
		if err := t.VerifyDataContext(ctx); err != nil {
			return "", nil, fmt.Errorf("verifying the cached data: %w", err)
		}
	}

	chosen, err := pick(t.Files(), wanted)
	if err != nil {
		return "", nil, err
	}
	// Pieces start at priority zero, meaning "not wanted": only what is asked for is downloaded.
	for _, f := range chosen {
		f.Download()
		found = append(found, f.Path())
	}
	opts.log("downloading %d file(s) out of %d from torrent %s", len(chosen), len(t.Files()), t.Name())

	if err := wait(ctx, chosen, opts); err != nil {
		return "", nil, err
	}

	// The client keeps unfinished files with a ".part" suffix and renames them once they are
	// complete, but the rename lands after all the bytes are already there: whoever looks for the
	// final name straight away may not find it, and the installation would fail with a "no such
	// file" while the file sits right in front of it. So the name that really exists is taken. A
	// ".part" here is not half a file: the pieces have already been checked against the torrent
	// hashes, and whoever installs verifies the sha256 of what it copies anyway.
	for i := range found {
		found[i] = onDisk(dataDir, found[i])
	}
	return dataDir, found, nil
}

// onDisk says under which name the file really exists in the data directory: the final one if it
// is there, otherwise the ".part" one. If neither is there the final name is returned, so that the
// error that follows talks about the file one would expect.
func onDisk(dataDir, rel string) string {
	if _, err := os.Stat(filepath.Join(dataDir, filepath.FromSlash(rel))); err == nil {
		return rel
	}
	partial := rel + ".part"
	if _, err := os.Stat(filepath.Join(dataDir, filepath.FromSlash(partial))); err == nil {
		return partial
	}
	return rel
}

// peerList turns addresses written as text into what the library expects.
func peerList(addresses []string) []at.PeerInfo {
	out := make([]at.PeerInfo, 0, len(addresses))
	for _, a := range addresses {
		out = append(out, at.PeerInfo{Addr: stringAddr(a), Source: at.PeerSourceDirect, Trusted: true})
	}
	return out
}

// stringAddr is an address already in text form.
type stringAddr string

func (s stringAddr) String() string { return string(s) }

// pick matches the requested paths against the files of the torrent.
func pick(files []*at.File, wanted []string) ([]*at.File, error) {
	paths := make([]string, len(files))
	for i, f := range files {
		paths[i] = f.Path()
	}

	var chosen []*at.File
	for _, w := range wanted {
		i := fileIndex(paths, w)
		if i < 0 {
			return nil, fmt.Errorf("%q is not in the torrent (it holds %d files, for instance %s)",
				w, len(paths), examples(paths))
		}
		chosen = append(chosen, files[i])
	}
	return chosen, nil
}

// fileIndex looks a path up among the torrent's own: exact first, then ignoring case, the way it
// is done with archives.
func fileIndex(paths []string, want string) int {
	for i, p := range paths {
		if p == want {
			return i
		}
	}
	for i, p := range paths {
		if strings.EqualFold(p, want) {
			return i
		}
	}
	return -1
}

// examples only exists to make the error message useful when a path cannot be found.
func examples(paths []string) string {
	if len(paths) > 3 {
		paths = paths[:3]
	}
	return strings.Join(paths, ", ")
}

// wait waits for the chosen files to be complete, reporting the progress.
func wait(ctx context.Context, chosen []*at.File, opts Options) error {
	var total int64
	for _, f := range chosen {
		total += f.Length()
	}

	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		var done int64
		for _, f := range chosen {
			done += f.BytesCompleted()
		}
		if opts.Progress != nil {
			opts.Progress(label(chosen), done, total)
		}
		if done >= total {
			return nil
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

// label is the wording to show while waiting.
func label(chosen []*at.File) string {
	if len(chosen) == 1 {
		return filepath.Base(chosen[0].Path())
	}
	return fmt.Sprintf("%d files from the torrent", len(chosen))
}
