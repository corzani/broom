package gui

import (
	"math"
	"sort"
	"strings"
	"unicode"

	"broom/internal/catalog"
)

// Any long enough name contains almost any short sequence of letters somewhere, so the question is
// never whether a name matches but which match was meant. That is what the scoring decides.
const (
	scoreRun   = 14 // each letter after the first of an unbroken run
	scoreWord  = 10 // a letter that begins a word
	scoreHead  = 12 // the first letter of the name
	penaltyGap = 2  // per letter skipped, which also penalises a match that starts late

	authorPenalty = 40
)

// match considers every alignment, not the first one found. Taking each letter where it first
// appears is simpler and gets the common case wrong: asked for "res" in "Ashes: Hard Reset" it
// takes the r of "Hard" and never reaches the word the letters spell.
func match(query, target string) (int, bool) {
	q := []rune(strings.ToLower(query))
	if len(q) == 0 {
		return 0, true
	}
	t := []rune(target)
	lower := []rune(strings.ToLower(target))
	if len(q) > len(t) {
		return 0, false
	}

	// Kept away from the smallest integer so subtracting a penalty cannot wrap it into a good score.
	const none = math.MinInt / 4

	prev := make([]int, len(t)) // best score of the query so far, ending at each place
	cur := make([]int, len(t))
	for i, want := range q {
		// run is the best the letters before this one can offer here, gaps already charged for.
		run := none
		if i == 0 {
			run = 0
		}
		for j := range t {
			cur[j] = none
			if lower[j] == want {
				best := run
				if i > 0 && j > 0 && prev[j-1] > none {
					if c := prev[j-1] + scoreRun; c > best {
						best = c
					}
				}
				if best > none {
					cur[j] = best + bonus(t, j)
				}
			}
			next := run - penaltyGap
			if i > 0 && prev[j] > next {
				next = prev[j]
			}
			run = next
		}
		prev, cur = cur, prev
	}

	best := none
	for _, v := range prev {
		if v > best {
			best = v
		}
	}
	if best <= none {
		return 0, false
	}
	return best - len(t)/8, true // a short name that matches is the better answer
}

func bonus(t []rune, j int) int {
	switch {
	case j == 0:
		return scoreHead
	case wordStart(t, j):
		return scoreWord
	}
	return 0
}

// wordStart also treats a capital after a small letter as one, which is how "HardReset" is read.
func wordStart(t []rune, i int) bool {
	if i == 0 {
		return true
	}
	prev := t[i-1]
	if !unicode.IsLetter(prev) && !unicode.IsDigit(prev) {
		return true
	}
	return unicode.IsUpper(t[i]) && unicode.IsLower(prev)
}

// rank never looks at the description: a loose match over two hundred words of prose is satisfied
// by almost any letters at all, which would mean every game matching every query.
func rank(g catalog.Game, query string) (int, bool) {
	best, ok := match(query, g.Name)
	if a, found := match(query, g.Author); found && a-authorPenalty > best {
		best, ok = a-authorPenalty, true
	} else if found && !ok {
		best, ok = a-authorPenalty, true
	}
	return best, ok
}

// filter returns the matching games best first, or everything in the catalogue's own order when
// there is no query: a shelf that reshuffles itself when the search is cleared is one you lose.
func filter(games []catalog.Game, query string) []int {
	out := make([]int, 0, len(games))
	if strings.TrimSpace(query) == "" {
		for i := range games {
			out = append(out, i)
		}
		return out
	}

	scores := make(map[int]int, len(games))
	for i, g := range games {
		if s, ok := rank(g, query); ok {
			scores[i] = s
			out = append(out, i)
		}
	}
	// Stable so that typing the same thing twice gives the same shelf.
	sort.SliceStable(out, func(a, b int) bool { return scores[out[a]] > scores[out[b]] })
	return out
}
