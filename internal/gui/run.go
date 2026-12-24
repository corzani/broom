package gui

import (
	"context"

	"broom/internal/fetch"
	"broom/internal/store"
)

// start is what the one button does, and what it does depends on the state of the game: one that
// is here is played, one that is not is fetched. The same key because it is the same intention.
func (g *grid) start() {
	id := g.chosen()
	if id < 0 || g.running || g.installing {
		return
	}
	if g.state[id] != store.Installed {
		g.install(id)
		return
	}
	if g.engErr != nil {
		return
	}

	game, l, eng := g.games[id], g.layout, g.eng
	done := make(chan error, 1)
	g.running, g.runErr, g.done = true, nil, done
	if g.aside != nil {
		g.aside(true)
	}
	go func() { done <- eng.Run(game, l, func(string) {}) }()
}

func (g *grid) install(id int) {
	game, l, games := g.games[id], g.layout, g.games

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	g.installing, g.installErr, g.installed, g.cancel = true, nil, done, cancel

	g.progress.Lock()
	g.onFile, g.done64, g.total64 = "", 0, 0
	g.progress.Unlock()

	go func() {
		done <- fetch.Install(ctx, game, l, fetch.Options{
			Keep: fetch.KeepShared(games, l),
			Progress: func(file string, at, total int64) {
				g.progress.Lock()
				g.onFile, g.done64, g.total64 = file, at, total
				g.progress.Unlock()
			},
		})
	}()
}

// stop leaves what has come down in the cache, so asking again carries on from there.
func (g *grid) stop() bool {
	if !g.installing || g.cancel == nil {
		return false
	}
	g.cancel()
	return true
}
