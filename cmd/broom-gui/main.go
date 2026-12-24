// Command broom-gui opens broom's graphical shelf.
package main

import (
	"flag"
	"fmt"
	"os"

	"broom/internal/gui"
	"broom/internal/store"
)

func main() {
	catalogDir := flag.String("catalog", "", "catalogue directory (default: $XDG_CONFIG_HOME/broom/catalog)")
	shot := flag.String("shot", "", "draw one frame into this PNG and exit, instead of opening a window")
	width := flag.Int("width", 1280, "window width")
	height := flag.Int("height", 720, "window height")
	sel := flag.Int("select", 0, "with --shot, which game to draw the grid on")
	windowed := flag.Bool("windowed", false, "open a window instead of taking the whole screen")
	eng := flag.String("engine", "", "path to the engine to run games with (default: look for one)")
	unread := flag.Bool("unread", false, "with --shot, draw the list of catalogue files that could not be read")
	detail := flag.Bool("detail", false, "with --shot, draw the chosen game's own page")
	find := flag.String("find", "", "with --shot, draw the shelf with the search open on this query")
	demo := flag.Int("demo", 0, "add this many invented games, to judge the arrangement with enough in it")
	flag.Parse()

	if *catalogDir == "" {
		dir, err := store.DefaultCatalogDir()
		if err != nil {
			fail(err)
		}
		*catalogDir = dir
	}
	root, err := store.DataDir()
	if err != nil {
		fail(err)
	}

	err = gui.Run(*catalogDir, store.Layout{Root: root}, gui.Options{
		Shot: *shot, Width: *width, Height: *height, Select: *sel, Windowed: *windowed, Demo: *demo, Find: *find, Engine: *eng, Detail: *detail, Unread: *unread,
	})
	if err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}
