package source

import (
	"context"
	"slices"
	"testing"

	"broom/internal/catalog"
)

func sampleGames() []catalog.Game {
	return []catalog.Game{
		{ID: "1", Name: "Ashes 2063", Author: "Vostyok", Description: "Post-apocalyptic adventure, cyberpunk."},
		{ID: "2", Name: "Ashes: Afterglow", Author: "Vostyok", Description: "The sequel."},
		{ID: "3", Name: "Sunlust", Author: "Ribbiks", Description: "Hard megawad."},
		{ID: "4", Name: "Freedoom Phase 1", Author: "The Freedoom Project", Description: "Free game."},
	}
}

// names lists the names that were found, which is what the comparisons care about.
func names(results []Result) []string {
	out := make([]string, 0, len(results))
	for _, r := range results {
		out = append(out, r.Game.Name)
	}
	return out
}

func TestLocalSearch(t *testing.T) {
	l := Local{Games: sampleGames()}

	cases := []struct {
		name  string
		query string
		want  []string
	}{
		{
			"empty query: everything there is",
			"",
			[]string{"Ashes 2063", "Ashes: Afterglow", "Sunlust", "Freedoom Phase 1"},
		},
		{
			"by name, ignoring case",
			"SUNLUST",
			[]string{"Sunlust"},
		},
		{
			"by author",
			"vostyok",
			[]string{"Ashes 2063", "Ashes: Afterglow"},
		},
		{
			"by description: a genre is searched for, not a title",
			"cyberpunk",
			[]string{"Ashes 2063"},
		},
		{
			"more terms narrow, they do not widen",
			"ashes afterglow",
			[]string{"Ashes: Afterglow"},
		},
		{
			"terms may sit in different fields",
			"vostyok sequel",
			[]string{"Ashes: Afterglow"},
		},
		{
			"nothing matches",
			"quake",
			[]string{},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			results, err := l.Search(context.Background(), c.query)
			if err != nil {
				t.Fatalf("Search(%q) returned an error: %v", c.query, err)
			}
			if got := names(results); !slices.Equal(got, c.want) {
				t.Errorf("Search(%q) = %v, want %v", c.query, got, c.want)
			}
		})
	}
}

// Every result must carry its origin: once there is more than one source, that is how a game from
// the local catalogue is told apart from one found on the network.
func TestResultsCarryTheirOrigin(t *testing.T) {
	l := Local{Games: sampleGames()}
	results, err := l.Search(context.Background(), "sunlust")
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("results = %d", len(results))
	}
	if results[0].From != l.Name() {
		t.Errorf("origin = %q, want %q", results[0].From, l.Name())
	}
}

// Local must satisfy Source: if the signature ever changes, it has to break here and not in the TUI.
func TestLocalIsASource(t *testing.T) {
	var s Source = Local{Games: sampleGames()}
	if s.Name() == "" {
		t.Error("a source must have a name to show")
	}
}

func TestGames(t *testing.T) {
	l := Local{Games: sampleGames()}
	results, err := l.Search(context.Background(), "vostyok")
	if err != nil {
		t.Fatal(err)
	}
	g := Games(results)
	if len(g) != 2 || g[0].Name != "Ashes 2063" {
		t.Errorf("Games() = %v", g)
	}
}
