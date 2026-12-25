package gui

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	"broom/internal/catalog"
	"broom/internal/engine"
	"broom/internal/store"
)

// The button has to actually start something and to notice when it stops. That is two things that
// cannot be seen in a picture of the screen: the engine is run on a goroutine of its own so that
// the window keeps drawing, and what comes back has to find its way onto the page.
//
// No game is opened. The engine here is /bin/true, which is a program that starts, does nothing
// and succeeds — everything Run does around it, the path checks and the directories and the log,
// happens for real.
func TestStartRunsTheEngineAndComesBack(t *testing.T) {
	l := store.Layout{Root: t.TempDir()}
	game := catalog.Game{ID: "test0001", Name: "A Game"}

	g := &grid{
		games:  []catalog.Game{game},
		state:  []store.Install{store.Installed},
		view:   []int{0},
		layout: l,
		eng:    engine.Engine{Command: []string{"/bin/true"}},
		disk:   map[int]int64{},
	}

	g.start()
	if !g.running {
		t.Fatal("pressing start left nothing running")
	}

	select {
	case err := <-g.done:
		if err != nil {
			t.Fatalf("the engine returned %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the engine never came back")
	}
}

// A game that is not installed has nothing to run, and the button must not pretend otherwise.
func TestStartRefusesWhatIsNotInstalled(t *testing.T) {
	g := &grid{
		games:  []catalog.Game{{ID: "test0002", Name: "Not Here"}},
		state:  []store.Install{store.NotInstalled},
		view:   []int{0},
		layout: store.Layout{Root: t.TempDir()},
		eng:    engine.Engine{Command: []string{"/bin/true"}},
		disk:   map[int]int64{},
	}

	g.start()
	if g.running || g.done != nil {
		t.Error("start ran something for a game that is not installed")
	}
	// It is fetched instead, and the directory cannot go away while that is still writing to it.
	select {
	case <-g.installed:
	case <-time.After(20 * time.Second):
		t.Fatal("the installation never came back")
	}
}

// With no engine found there is nothing to run it with, whatever the state of the game.
func TestStartRefusesWithoutAnEngine(t *testing.T) {
	g := &grid{
		games:  []catalog.Game{{ID: "test0003", Name: "A Game"}},
		state:  []store.Install{store.Installed},
		view:   []int{0},
		layout: store.Layout{Root: t.TempDir()},
		engErr: engine.ErrSandboxed{},
		disk:   map[int]int64{},
	}

	g.start()
	if g.running {
		t.Error("start ran something with no engine to run it with")
	}
}

// The same button fetches a game that is not here yet. What matters is that the work happens
// somewhere else — the window has to keep drawing while a gigabyte comes down — and that what it
// has to say about itself arrives back safely across that boundary.
func TestInstallFetchesAndReportsBack(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "thing.wad")
	body := bytes.Repeat([]byte("broom"), 4096)
	if err := os.WriteFile(src, body, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)

	l := store.Layout{Root: filepath.Join(dir, "data")}
	game := catalog.Game{
		ID: "test0005", Name: "A Game", IWAD: "doom2",
		Files: []catalog.File{{
			URL:    "file://" + src,
			SHA256: hex.EncodeToString(sum[:]),
			Size:   int64(len(body)),
		}},
	}

	g := &grid{
		games:  []catalog.Game{game},
		state:  []store.Install{store.NotInstalled},
		view:   []int{0},
		layout: l,
		disk:   map[int]int64{},
		loaded: make([]bool, 1),
		covers: make([]texture, 1), blurred: make([]texture, 1), hues: make([][3]float32, 1),
	}

	g.install(0)
	if !g.installing {
		t.Fatal("pressing install left nothing running")
	}

	select {
	case err := <-g.installed:
		if err != nil {
			t.Fatalf("the installation failed: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the installation never came back")
	}

	if got := l.InstallState(game); got != store.Installed {
		t.Errorf("after installing, the game is %v", got)
	}
	if _, err := os.Stat(filepath.Join(l.Files(game.ID), "thing.wad")); err != nil {
		t.Errorf("the file is not where it should be: %v", err)
	}
}

// And it can be called off. What has arrived stays in the cache, so asking again does not start
// the gigabyte over; what must not happen is the window being left believing it is still going.
func TestInstallCanBeStopped(t *testing.T) {
	g := &grid{
		games:  []catalog.Game{{ID: "test0006", Name: "A Game", IWAD: "doom2"}},
		state:  []store.Install{store.NotInstalled},
		view:   []int{0},
		layout: store.Layout{Root: t.TempDir()},
		disk:   map[int]int64{},
		loaded: make([]bool, 1),
		covers: make([]texture, 1), blurred: make([]texture, 1), hues: make([][3]float32, 1),
	}

	if g.stop() {
		t.Error("stopping when nothing is running must do nothing")
	}
	g.install(0)
	if !g.stop() {
		t.Error("an installation under way must be stoppable")
	}
	select {
	case <-g.installed:
	case <-time.After(20 * time.Second):
		t.Fatal("a stopped installation never came back")
	}
}
