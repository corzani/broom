package torrent

import (
	"path/filepath"
	"strings"
	"testing"
)

// The parts that talk to the network cannot be exercised without a real swarm: what is tested here
// is the choice of the files inside the torrent and the messages, which is where mistakes are
// actually made.

func TestFileIndex(t *testing.T) {
	paths := []string{
		"Package/Resources/MENU.PK3",
		"Package/Resources/episode.pk3",
		"Package/readme.txt",
	}
	tests := []struct {
		name string
		want string
		idx  int
	}{
		{"exact", "Package/Resources/episode.pk3", 1},
		{"different case", "Package/Resources/menu.pk3", 0},
		{"all uppercase", "PACKAGE/README.TXT", 2},
		{"missing", "Package/missing.pk3", -1},
		{"the name alone is not enough", "episode.pk3", -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fileIndex(paths, tt.want); got != tt.idx {
				t.Errorf("fileIndex(%q) = %d, want %d", tt.want, got, tt.idx)
			}
		})
	}
}

func TestExamples(t *testing.T) {
	long := []string{"a", "b", "c", "d", "e"}
	got := examples(long)
	if strings.Count(got, ",") != 2 {
		t.Errorf("examples() = %q, expected only three", got)
	}
	if got := examples([]string{"only"}); got != "only" {
		t.Errorf("examples() = %q", got)
	}
}

func TestDataDir(t *testing.T) {
	if got, want := DataDir("/cache/broom/downloads"), filepath.Join("/cache/broom/downloads", "torrents"); got != want {
		t.Errorf("DataDir() = %q, want %q", got, want)
	}
}

// Sharing is asked for, never assumed: without it nothing is uploaded and no port is opened.
func TestSharingIsOffUnlessAskedFor(t *testing.T) {
	if cfg := clientConfig(t.TempDir(), Options{}); cfg.Seed || !cfg.NoUpload || !cfg.NoDefaultPortForwarding {
		t.Errorf("by default: Seed %v, NoUpload %v, NoDefaultPortForwarding %v", cfg.Seed, cfg.NoUpload, cfg.NoDefaultPortForwarding)
	}
	if cfg := clientConfig(t.TempDir(), Options{Seed: true}); !cfg.Seed || cfg.NoUpload || cfg.NoDefaultPortForwarding {
		t.Errorf("when asked for: Seed %v, NoUpload %v, NoDefaultPortForwarding %v", cfg.Seed, cfg.NoUpload, cfg.NoDefaultPortForwarding)
	}
}

func TestCloseAllWithNoClient(t *testing.T) {
	// Closing when nothing was ever downloaded must not blow up: it happens on every exit of
	// broom, which is the normal case.
	CloseAll()
	CloseAll()
}
