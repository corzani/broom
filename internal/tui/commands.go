package tui

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"

	"broom/internal/catalog"
	"broom/internal/desktop"
	"broom/internal/engine"
	"broom/internal/fetch"
	"broom/internal/iwad"
	"broom/internal/source"
	"broom/internal/store"
)

// action is the kind of long operation under way.
type action int

const (
	actInstall action = iota
	actPlay
	actVerify
	actDelete
	actIWAD
)

func (a action) String() string {
	switch a {
	case actInstall:
		return "installation"
	case actPlay:
		return "session"
	case actVerify:
		return "check"
	case actIWAD:
		return "IWAD download"
	}
	return "deletion"
}

// Messages exchanged with the long operations. They always carry the operation they come from:
// several things can be coming down at once — a game while the bootstrap fetches an IWAD, for
// instance — and without that mark the two progresses would end up in the same bar.
type (
	logMsg struct {
		action action
		id     string
		text   string
	}
	progressMsg struct {
		action      action
		id          string
		file        string
		done, total int64
	}
	doneMsg struct {
		action action
		id     string
		err    error
	}
	catalogMsg struct {
		games    []catalog.Game
		problems []catalog.Problem
		err      error
	}
	// shortcutMsg says how the menu entry went: created or removed.
	shortcutMsg struct {
		id      string
		path    string
		created bool
		err     error
	}
	// resultsMsg carries the outcome of a search. It brings along the query it was born from,
	// because the answers can arrive out of order when the source is slow: without it, an old
	// search arriving late would overwrite a more recent one.
	resultsMsg struct {
		query   string
		results []source.Result
		err     error
	}
)

// loadCatalog reads the catalogue off the disk again.
func loadCatalog(dir, cached string) tea.Cmd {
	return func() tea.Msg {
		games, problems, err := catalog.LoadAll(dir, cached)
		return catalogMsg{games: games, problems: problems, err: err}
	}
}

// search queries the source inside a command, not inside Update. Today the source is the catalogue
// held in memory and answers instantly, so it looks like a pointless detour; it is there for the
// day the source lives on the network, because a slow or failing search must neither block nor
// break the interface.
func search(s source.Source, query string) tea.Cmd {
	return func() tea.Msg {
		res, err := s.Search(context.Background(), query)
		return resultsMsg{query: query, results: res, err: err}
	}
}

// shortcut creates the game's menu entry, or removes it when it is already there. It sits in a
// command and not inside Update because writing even a small file is I/O, and the rule is that
// Update never blocks. It does not go through the channel of the long operations: it finishes at
// once and has a single outcome.
func shortcut(g catalog.Game, catalogDir string) tea.Cmd {
	return func() tea.Msg {
		opts := desktop.Options{Catalog: catalogDir}

		if desktop.Exists(g.ID, opts) {
			err := desktop.Remove(g.ID, opts)
			if err == nil {
				desktop.Refresh(opts)
			}
			return shortcutMsg{id: g.ID, err: err}
		}

		path, err := desktop.Write(g, opts)
		if err == nil {
			desktop.Refresh(opts)
		}
		return shortcutMsg{id: g.ID, path: path, created: true, err: err}
	}
}

// waitFor waits for the next message of the operation under way.
func waitFor(ch <-chan tea.Msg) tea.Cmd {
	return func() tea.Msg { return <-ch }
}

// send does not block: when the TUI is behind, the progress messages are lost without harm.
func send(ch chan<- tea.Msg, msg tea.Msg) {
	select {
	case ch <- msg:
	default:
	}
}

// options wires fetch's callbacks to the message channel, marking them with the operation.
func options(ch chan tea.Msg, a action, id string) fetch.Options {
	return fetch.Options{
		// Sharing goes on while broom is open: on exit CloseAll stops everything.
		Seed: true,
		Log:  func(s string) { send(ch, logMsg{action: a, id: id, text: s}) },
		Progress: func(file string, done, total int64) {
			send(ch, progressMsg{action: a, id: id, file: file, done: done, total: total})
		},
	}
}

// start returns the command that sends the operation into a goroutine and waits for its first
// message. The goroutine starts when Bubble Tea runs the command, not while it is being built: that
// way Update stays free of side effects and nothing starts by itself in the tests. The final
// message cannot be lost, so that one is sent blocking.
func start(ch chan tea.Msg, a action, id string, run func(fetch.Options) error) tea.Cmd {
	return func() tea.Msg {
		go func() {
			err := run(options(ch, a, id))
			ch <- doneMsg{action: a, id: id, err: err}
		}()
		return <-ch
	}
}

// startInstall takes the whole catalogue and not only the game because of the cache: once the
// installation is done the downloaded archive is thrown away, unless another game that is not
// installed yet is waiting for the same one.
func startInstall(ch chan tea.Msg, g catalog.Game, games []catalog.Game, l store.Layout) tea.Cmd {
	return start(ch, actInstall, g.ID, func(o fetch.Options) error {
		o.Keep = fetch.KeepShared(games, l)
		return fetch.Install(context.Background(), g, l, o)
	})
}

func startVerify(ch chan tea.Msg, g catalog.Game, l store.Layout) tea.Cmd {
	return start(ch, actVerify, g.ID, func(o fetch.Options) error {
		return fetch.Verify(g, l, o)
	})
}

func startPlay(ch chan tea.Msg, g catalog.Game, l store.Layout, e engine.Engine) tea.Cmd {
	return start(ch, actPlay, g.ID, func(o fetch.Options) error {
		// The options carry the log the TUI already shows: whatever Run has to say about the
		// sandbox arrives on the same line as everything else.
		return e.Run(g, l, o.Log)
	})
}

// startIWAD gets a free IWAD while the user carries on using the list.
func startIWAD(ch chan tea.Msg, key string, l store.Layout) tea.Cmd {
	return start(ch, actIWAD, key, func(o fetch.Options) error {
		s, ok := iwad.Sources[key]
		if !ok {
			return fmt.Errorf("%s cannot be downloaded", key)
		}
		cache, err := store.DownloadsDir()
		if err != nil {
			return err
		}
		_, err = iwad.Fetch(context.Background(), s, l.Shared(), cache, o)
		return err
	})
}

func startDelete(ch chan tea.Msg, g catalog.Game, l store.Layout, keepSaves bool) tea.Cmd {
	return start(ch, actDelete, g.ID, func(fetch.Options) error {
		if err := l.Remove(g.ID, keepSaves); err != nil {
			return err
		}
		// Game gone, its menu entry gone: a shortcut to a game that is no longer there would stay
		// among the applications and fail on click, without saying why.
		opts := desktop.Options{}
		if err := desktop.Remove(g.ID, opts); err != nil {
			return err
		}
		desktop.Refresh(opts)
		return nil
	})
}
