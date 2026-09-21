// Package source says where the games you can search for come from.
//
// Today the only source is the catalogue broom already holds in memory, and for that a search
// could have been a plain function. It is an interface anyway, and the search returns its results
// through a message instead of a return value, because tomorrow a network source (idgames,
// Internet Archive) must be able to slot in without rewriting the TUI: that one will take seconds
// and may fail, two things a direct call inside Update cannot cope with. The cost of this choice
// now is a few extra lines; the cost of not making it would be redoing the interface later.
package source

import (
	"context"
	"strings"

	"broom/internal/catalog"
)

// Result is a game that was found, along with where it was found. The origin is there to show the
// user where an entry comes from once there is more than one source.
type Result struct {
	Game catalog.Game
	From string
}

// Source is somewhere to search for games. Implementations must honour the context: a cancelled
// search is to be abandoned, not carried to completion out of diligence.
type Source interface {
	// Name is how the source introduces itself to the user.
	Name() string
	// Search returns the games matching the query. An empty query means "everything you have":
	// that is the case of someone who opens the search and has not typed anything yet.
	Search(ctx context.Context, query string) ([]Result, error)
}

// Local searches the catalogue already loaded: the user's YAML files plus the ones built into the
// binary. It does not touch the network and cannot fail.
type Local struct {
	Games []catalog.Game
}

// Name satisfies Source.
func (l Local) Name() string { return "catalogue" }

// Search satisfies Source. The order of the games is the one the catalogue provides, alphabetical:
// the search picks which ones to show, not in what order.
func (l Local) Search(_ context.Context, query string) ([]Result, error) {
	terms := strings.Fields(strings.ToLower(query))

	out := make([]Result, 0, len(l.Games))
	for _, g := range l.Games {
		if Matches(g, terms) {
			out = append(out, Result{Game: g, From: l.Name()})
		}
	}
	return out, nil
}

// Matches says whether a game satisfies every term searched for. All of them are required, not any
// one of them: typing "ashes afterglow" is meant to narrow, not to widen. Name, author and
// description are all searched, because someone typing "cyberpunk" is not after a title but a genre.
func Matches(g catalog.Game, terms []string) bool {
	if len(terms) == 0 {
		return true
	}

	text := strings.ToLower(g.Name + " " + g.Author + " " + g.Description)
	for _, t := range terms {
		if !strings.Contains(text, t) {
			return false
		}
	}
	return true
}

// Games pulls just the games out of a list of results, for callers that do not need the origin.
func Games(results []Result) []catalog.Game {
	out := make([]catalog.Game, 0, len(results))
	for _, r := range results {
		out = append(out, r.Game)
	}
	return out
}
