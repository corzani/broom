package fetch

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// one is a catalogue holding a single game, named as asked.
func one(name string) string {
	return "id: e9feb1324fbf\nname: " + name + "\niwad: doom2\nfiles:\n  - url: https://example.org/mod.zip\n    sha256: \"" +
		strings.Repeat("a", 64) + "\"\n    load: [mod.wad]\n"
}

func TestCatalogFetches(t *testing.T) {
	body := one("first") + "---\n" + strings.Replace(one("second"), "e9feb1324fbf", "863d3db8fb74", 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(body))
	}))
	defer srv.Close()

	dst := filepath.Join(t.TempDir(), "catalog.yaml")
	n, changed, err := Catalog(t.Context(), srv.URL, dst, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 || !changed {
		t.Errorf("games = %d, changed = %v; want 2, true", n, changed)
	}

	// Asked again with the same answer, nothing is new and it says so rather than pretending.
	n, changed, err = Catalog(t.Context(), srv.URL, dst, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 || changed {
		t.Errorf("games = %d, changed = %v; want 2, false", n, changed)
	}
}

// The one that matters. A catalogue arriving broken must not take away the one already there: it
// is parsed before it is allowed to replace anything, and the machine it happens on may well be
// offline by the time anybody notices.
func TestABrokenDownloadKeepsTheOldCatalogue(t *testing.T) {
	body := one("the good one")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(body))
	}))
	defer srv.Close()

	dst := filepath.Join(t.TempDir(), "catalog.yaml")
	if _, _, err := Catalog(t.Context(), srv.URL, dst, Options{}); err != nil {
		t.Fatal(err)
	}

	// The server starts answering rubbish.
	body = "id: not-an-id\nthis is not a game\n"
	if _, _, err := Catalog(t.Context(), srv.URL, dst, Options{}); err == nil {
		t.Fatal("a catalogue that does not parse had to be refused")
	}

	kept, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(kept), "the good one") {
		t.Errorf("the old catalogue was lost:\n%s", kept)
	}
	// And nothing is left lying around for the next attempt to trip over.
	if _, err := os.Stat(dst + ".new"); !os.IsNotExist(err) {
		t.Error("the staging file was left behind")
	}
}
