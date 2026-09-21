package torrent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	at "github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

// A make-believe swarm, entirely inside the test process: a seeder that owns the files and broom's
// client asking for them. No tracker, no DHT, just loopback: the tests stay fast, never touch the
// network and genuinely exercise the part that used not to be covered.

// swarm prepares the content, makes a torrent out of it, starts the seeder and returns the magnet
// along with the address to find it at.
func swarm(t *testing.T, contents map[string]string) (magnet, peer string) {
	t.Helper()

	// The files the seeder owns, inside a directory that will give the torrent its name.
	root := filepath.Join(t.TempDir(), "Package")
	for name, text := range contents {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	info := metainfo.Info{PieceLength: 32 * 1024}
	if err := info.BuildFromFilePath(root); err != nil {
		t.Fatal(err)
	}
	mi := metainfo.MetaInfo{}
	mi.SetDefaults()
	var err error
	// InfoBytes are obtained by serialising the info as bencode, the way the library itself does.
	mi.InfoBytes, err = bencode.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}

	cfg := at.NewDefaultClientConfig()
	cfg.DataDir = filepath.Dir(root) // the data is already here: the seeder finds it complete
	cfg.Seed = true
	cfg.NoDHT = true
	cfg.DisableTrackers = true
	cfg.DisablePEX = true
	cfg.ListenPort = 0 // any port, so as not to quarrel with other tests
	cfg.DisableIPv6 = true

	seeder, err := at.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { seeder.Close() })

	tor, err := seeder.AddTorrent(&mi)
	if err != nil {
		t.Fatal(err)
	}
	<-tor.GotInfo()
	// The seeder has to consider itself complete: it verifies the pieces it already has on disk.
	if err := tor.VerifyData(); err != nil {
		t.Fatal(err)
	}

	m := mi.Magnet(nil, &info)
	return m.String(), fmt.Sprintf("127.0.0.1:%d", seeder.LocalPort())
}

// isolatedOptions configures broom's client so that it only talks to the local seeder.
func isolatedOptions(peer string) Options {
	return Options{
		Peers: []string{peer},
		Config: func(cfg *at.ClientConfig) {
			cfg.NoDHT = true
			cfg.DisableTrackers = true
			cfg.DisablePEX = true
			cfg.DisableIPv6 = true
			cfg.ListenPort = 0
		},
	}
}

func TestFetchFromLocalSwarm(t *testing.T) {
	CloseAll() // there is one client per process: start clean
	t.Cleanup(CloseAll)

	wanted := strings.Repeat("game maps ", 7500) // ~75 kB, so there are several pieces to fetch
	other := strings.Repeat("stuff nobody needs ", 5000)
	magnet, peer := swarm(t, map[string]string{
		"Resources/GAME.PK3":  wanted,
		"Resources/other.pk3": other,
		"readme.txt":          "not requested",
	})

	cache := t.TempDir()
	opts := isolatedOptions(peer)
	var lines []string
	opts.Log = func(s string) { lines = append(lines, s) }
	var lastDone, lastTotal int64
	opts.Progress = func(_ string, done, total int64) { lastDone, lastTotal = done, total }

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// The path is written in lowercase while the torrent has it in uppercase: it must be found
	// all the same.
	dataDir, found, err := Fetch(ctx, magnet, []string{"Package/Resources/game.pk3"}, cache, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0] != "Package/Resources/GAME.PK3" {
		t.Fatalf("paths found = %v", found)
	}

	downloaded := filepath.Join(dataDir, filepath.FromSlash(found[0]))
	b, err := os.ReadFile(downloaded)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != wanted {
		t.Errorf("the downloaded file does not match: %d bytes instead of %d", len(b), len(wanted))
	}

	// Genuinely selective: the other files must not have been downloaded.
	unwanted := filepath.Join(dataDir, "Package", "Resources", "other.pk3")
	if info, err := os.Stat(unwanted); err == nil && info.Size() == int64(len(other)) {
		t.Error("it downloaded a file nobody had asked for as well")
	}
	if lastTotal != int64(len(wanted)) || lastDone != lastTotal {
		t.Errorf("final progress = %d/%d, want %d", lastDone, lastTotal, len(wanted))
	}
	if !strings.Contains(strings.Join(lines, "\n"), "metadata") {
		t.Errorf("log = %v", lines)
	}
}

func TestFetchFromSwarmMissingFile(t *testing.T) {
	CloseAll()
	t.Cleanup(CloseAll)

	magnet, peer := swarm(t, map[string]string{"Resources/game.pk3": "content"})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	_, _, err := Fetch(ctx, magnet, []string{"Package/missing.pk3"}, t.TempDir(), isolatedOptions(peer))
	if err == nil || !strings.Contains(err.Error(), "is not in the torrent") {
		t.Fatalf("error = %v, expected it to say which file is missing", err)
	}
	// The message has to help: it lists a few paths that really are there.
	if err != nil && !strings.Contains(err.Error(), "Package/Resources/game.pk3") {
		t.Errorf("the message does not show the available paths: %v", err)
	}
}
