package tui

import (
	"fmt"
	"os"

	"charm.land/bubbles/v2/list"
	"charm.land/lipgloss/v2"

	"broom/internal/catalog"
	"broom/internal/iwad"
	"broom/internal/store"
)

// item is a game in the list, with the state worked out at the moment the list is built.
type item struct {
	game      catalog.Game
	state     store.Install
	iwadReady bool
	incoming  bool // its IWAD is being downloaded right now
	// hasSaves says whether anything of the user's own is on the disk for this game: saves or
	// screenshots. It is worked out when the list is built, like the rest of the state, so that
	// pressing a key never has to go and look.
	hasSaves bool
}

// ownFiles says whether the game brings files of its own. When it does not, it plays off the
// shared IWAD alone: there is nothing to install, nothing to check, and nothing to delete but
// what the user made. Freedoom is the case in point.
func (i item) ownFiles() bool { return len(i.game.Files) > 0 }

// savedDataExists says whether the game has anything of the user's own on the disk. For a game
// with no files of its own that is all there is under games/<id>/, so it decides whether there
// is anything to delete at all.
func savedDataExists(l store.Layout, id string) bool {
	for _, dir := range []string{l.Saves(id), l.Screenshots(id)} {
		if entries, err := os.ReadDir(dir); err == nil && len(entries) > 0 {
			return true
		}
	}
	return false
}

// playable says whether the game can be started as it is.
func (i item) playable() bool { return i.state == store.Installed && i.iwadReady }

// FilterValue is the text the search works on.
func (i item) FilterValue() string { return i.game.Name + " " + i.game.Author }

// status is what the list says on the right of a line: what is worth knowing that the page does
// not already say by itself.
//
// Each of the two pages holds games in one installation state — the library the installed ones,
// the search the ones that are not — so writing that state on every line of it says nothing at
// all. What is left is the state when it is the other one, which is how a game that needs updating
// stands out among the things to install, and the IWAD when the IWAD is a problem.
func (i item) status(library bool) string {
	key := i.game.IWADKey()
	iwad := ""
	switch {
	case key == "" || i.iwadReady:
	case i.incoming:
		iwad = fmt.Sprintf("IWAD %s incoming", key)
	default:
		iwad = fmt.Sprintf("IWAD %s missing", key)
	}

	state := ""
	if i.state != implied(library) {
		state = i.state.String()
	}
	switch {
	case state == "":
		return iwad
	case iwad == "":
		return state
	}
	return state + " · " + iwad
}

// implied is the installation state every game on the page has, and which therefore does not need
// saying.
func implied(library bool) store.Install {
	if library {
		return store.Installed
	}
	return store.NotInstalled
}

// shortStatus is what a narrow line says instead. The IWAD shrinks to a mark: "…" while it is
// being fetched, "!" while it is missing. A name cut down to a few letters stops saying which game
// it is, so on a narrow terminal it is the state that gives way first and the box under the list
// spells out what the mark stands for.
func (i item) shortStatus(library bool) string {
	mark := ""
	switch {
	case i.game.IWADKey() == "" || i.iwadReady:
	case i.incoming:
		mark = "…"
	default:
		mark = "!"
	}
	if i.state == implied(library) {
		return mark
	}
	if mark == "" {
		return i.state.String()
	}
	return i.state.String() + " " + mark
}

// statusStyle colours the state so that the list can be read by running down its right-hand edge:
// green is ready to play, red is something the user has to deal with, blue is under way.
func (i item) statusStyle() lipgloss.Style {
	switch {
	case i.incoming:
		return labelStyle
	case !i.iwadReady:
		return errorStyle
	case i.state == store.Installed:
		return okStyle
	case i.state == store.Outdated:
		return labelStyle
	}
	return dimStyle
}

// items builds the entries of the list, reading the state off the disk again. incoming are the
// IWADs broom is downloading at this very moment.
func items(games []catalog.Game, l store.Layout, incoming map[string]bool) []list.Item {
	out := make([]list.Item, 0, len(games))
	for _, g := range games {
		out = append(out, item{
			game:      g,
			state:     l.InstallState(g),
			iwadReady: iwadReady(g, l),
			incoming:  incoming[g.IWADKey()],
			hasSaves:  savedDataExists(l, g.ID),
		})
	}
	return out
}

// installedOnly keeps just the games that are already on the disk: that is what the library page
// shows. The others are found from the search.
func installedOnly(games []catalog.Game, l store.Layout) []catalog.Game {
	return pick(games, l, true)
}

// notInstalled keeps the games the search shows, which are the ones not already on the disk. A
// result one already has is not a result: the library is where those live, and listing them here
// again is a row spent saying "you have this one".
//
// A game that needs updating is not installed as far as this is concerned, and rightly so: it does
// not appear in the library either, and the search is where one presses "i" to put that right.
func notInstalled(games []catalog.Game, l store.Layout) []catalog.Game {
	return pick(games, l, false)
}

func pick(games []catalog.Game, l store.Layout, installed bool) []catalog.Game {
	out := make([]catalog.Game, 0, len(games))
	for _, g := range games {
		if (l.InstallState(g) == store.Installed) == installed {
			out = append(out, g)
		}
	}
	return out
}

// missingFree are the IWADs the games need, that are not in shared/ and that broom can get by
// itself because they are free. It is the list of the first start.
func missingFree(games []catalog.Game, l store.Layout) []string {
	var keys []string
	for _, key := range iwad.Required(games) {
		if !iwad.Free[key] {
			continue
		}
		if st, err := iwad.Resolve(key, l.Shared(), nil); err == nil && st.Ready() {
			continue
		}
		keys = append(keys, key)
	}
	return keys
}

// iwadReady says whether the game's IWAD is ready in shared/. Games bringing their own always are.
func iwadReady(g catalog.Game, l store.Layout) bool {
	key := g.IWADKey()
	if key == "" {
		return true
	}
	st, err := iwad.Resolve(key, l.Shared(), nil)
	return err == nil && st.Ready()
}
