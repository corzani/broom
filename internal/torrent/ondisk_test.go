package torrent

import (
	"os"
	"path/filepath"
	"testing"
)

// The client keeps unfinished files with a ".part" suffix and renames them once they are complete,
// but the rename lands after all the bytes are already there. Whoever looks for the final name
// straight away does not find it, and the installation would fail with a "no such file" while the
// file sits right in front of it: it actually happened when reinstalling Freedoom Phase 1 after a
// cache verification.
func TestOnDisk(t *testing.T) {
	dir := t.TempDir()

	create := func(rel string) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	create("Freedoom/final.wad")
	create("Freedoom/halfway.wad.part")
	create("Freedoom/bothOfThem.wad")
	create("Freedoom/bothOfThem.wad.part")

	cases := []struct {
		name string
		rel  string
		want string
	}{
		{"the final name is there", "Freedoom/final.wad", "Freedoom/final.wad"},
		{"only the .part is there", "Freedoom/halfway.wad", "Freedoom/halfway.wad.part"},
		{"both are there: the final one wins", "Freedoom/bothOfThem.wad", "Freedoom/bothOfThem.wad"},
		{"neither is there: the expected name comes back", "Freedoom/absent.wad", "Freedoom/absent.wad"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := onDisk(dir, c.rel); got != c.want {
				t.Errorf("onDisk(%q) = %q, want %q", c.rel, got, c.want)
			}
		})
	}
}
