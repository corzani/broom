package gui

import (
	"testing"

	"broom/internal/catalog"
)

func TestMatchAcceptsLettersInOrder(t *testing.T) {
	for _, c := range []struct {
		query, target string
		want          bool
	}{
		{"", "Ashes 2063", true},
		{"ashes", "Ashes 2063", true},
		{"afg", "Ashes: Afterglow", true},
		{"sqr", "The Adventures of Square", true},
		{"ASHES", "ashes 2063", true},
		{"2063", "Ashes 2063", true},
		{"zzz", "Ashes 2063", false},
		{"sehsa", "Ashes 2063", false}, // the same letters, the wrong order
	} {
		if _, ok := match(c.query, c.target); ok != c.want {
			t.Errorf("match(%q, %q) = %v, want %v", c.query, c.target, ok, c.want)
		}
	}
}

func TestMatchPrefersTheTighterMatch(t *testing.T) {
	together, _ := match("ash", "Ashes 2063")
	apart, _ := match("ash", "Adventures of Square: Hangar")
	if together <= apart {
		t.Errorf("letters together scored %d, letters scattered scored %d: the tight one must win",
			together, apart)
	}
}

func TestMatchPrefersAWordStart(t *testing.T) {
	start, _ := match("hr", "Hard Reset")
	inside, _ := match("hr", "Hardxreset")
	if start <= inside {
		t.Errorf("start of a word scored %d, inside a word scored %d", start, inside)
	}
}

// The greedy reading of this takes the r of "Hard" and can then never reach "Reset"; taking the
// best alignment instead finds the word the letters spell.
func TestMatchFindsTheWordAndNotTheFirstLetters(t *testing.T) {
	whole, ok := match("reset", "Ashes: Hard Reset")
	if !ok {
		t.Fatal(`"reset" must match "Ashes: Hard Reset"`)
	}
	scattered, _ := match("reset", "Rusted Elevator Shaft Entrance Tunnel")
	if whole <= scattered {
		t.Errorf("the word scored %d, the scattered letters scored %d", whole, scattered)
	}
}

func TestFilterRanksAndKeepsOrderWithoutAQuery(t *testing.T) {
	games := []catalog.Game{
		{Name: "Adventures of Square", Author: "Big Bad Bruce"},
		{Name: "Ashes: Afterglow", Author: "Vostyok"},
		{Name: "Ashes: Hard Reset", Author: "Vostyok"},
	}

	if got := filter(games, ""); len(got) != 3 || got[0] != 0 || got[2] != 2 {
		t.Errorf("an empty query must return everything in the order given, got %v", got)
	}

	got := filter(games, "afg")
	if len(got) != 1 || got[0] != 1 {
		t.Fatalf(`filter for "afg" = %v, want just Afterglow`, got)
	}

	// The author is searched too, and comes after any name that matches.
	if got := filter(games, "vostyok"); len(got) != 2 {
		t.Errorf(`filter for the author = %v, want both of Vostyok's`, got)
	}
}

func TestFilterDropsWhatDoesNotMatch(t *testing.T) {
	games := []catalog.Game{{Name: "Ashes 2063"}, {Name: "Freedoom Phase 1"}}
	if got := filter(games, "qqq"); len(got) != 0 {
		t.Errorf("filter for nonsense = %v, want nothing", got)
	}
}
