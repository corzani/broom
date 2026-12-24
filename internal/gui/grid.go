package gui

import (
	"context"
	"fmt"
	"image/color"
	"math"
	"strings"
	"sync"

	"github.com/go-gl/gl/v3.3-core/gl"

	"broom/internal/catalog"
	"broom/internal/engine"
	"broom/internal/store"
)

// Lengths are written for a screen 1080 tall and multiplied by grid.ui.
const (
	refHeight = 1080.0

	side     = 52
	topBar   = 84
	heroH    = 190
	shelfEnd = 86 // the fade the shelf disappears into at the foot
	shelfTop = 56 // the same at the top, cut into the line with the name in it
	gap      = 24
	corner   = 20
	gutter   = 32

	tileRatio = 8.0 / 5.0 // a title screen is 320x200
	wantCols  = 3
	tileMin   = 230

	titleSize = 50
	tileName  = 16
	bodySize  = 16
	smallSize = 13
)

type grid struct {
	games  []catalog.Game
	state  []store.Install
	layout store.Layout

	covers  []texture
	blurred []texture
	hues    [][3]float32
	loaded  []bool

	prog   *program
	labels *labels
	flat   texture
	dark   texture
	under  texture // the fade at the foot
	over   texture // the fade under the line along the top
	label  texture // the fade a name on a tile sits on
	sheen  texture
	wall   texture
	edges  texture
	speck  texture

	// view is which games are on the shelf and in what order. Everything that draws counts places
	// on the shelf and asks view what game is in each; everything read off the disk stays indexed
	// by the game, so narrowing the shelf and widening it again loses nothing.
	view []int
	at   int // a place on the shelf, not a game

	page     page
	overlay  page // what is being drawn while a page fades out, which page has stopped being
	open     float32
	problems []catalog.Problem

	eng     engine.Engine
	engErr  error
	running bool
	runErr  error
	done    chan error

	installing bool
	installErr error
	installed  chan error
	cancel     context.CancelFunc
	// The fetch runs on its own goroutine, so what it reports is behind a lock.
	progress sync.Mutex
	onFile   string
	done64   int64
	total64  int64

	aside func(running bool)
	disk  map[int]int64

	searching bool
	query     string

	scroll  float32
	lit     []float32
	halo    rect
	ambient [3]float32
	was     int // the cover the backdrop is fading away from
	mix     float32
	clock   float64
	shown   float64
	picked  float64

	screenW, screenH int
	cols             int
	tileW, tileH     float32
	top              float32
	area             rect
	ui               float32
}

func newGrid(games []catalog.Game, l store.Layout, eng engine.Engine, engErr error, problems []catalog.Problem) (*grid, error) {
	f, err := newFonts()
	if err != nil {
		return nil, err
	}
	p, err := newProgram()
	if err != nil {
		return nil, err
	}

	state := make([]store.Install, len(games))
	for i, g := range games {
		state[i] = l.InstallState(g)
	}
	return &grid{
		games:    games,
		state:    state,
		layout:   l,
		eng:      eng,
		engErr:   engErr,
		problems: problems,
		covers:   make([]texture, len(games)),
		blurred:  make([]texture, len(games)),
		hues:     make([][3]float32, len(games)),
		loaded:   make([]bool, len(games)),
		lit:      make([]float32, len(games)),
		mix:      1,
		view:     all(len(games)),
		disk:     map[int]int64{},
		prog:     p,
		labels:   newLabels(f),
		flat:     solid(color.RGBA{255, 255, 255, 255}),
		dark:     solid(color.RGBA{0, 0, 0, 190}),
		edges:    upload(vignette(160)),
		speck:    tiled(grain(128)),
		under:    upload(shelfFade(color.RGBA{4, 2, 10, 246}, 256, shelfEnd/float64(heroH+shelfEnd), true)),
		over:     upload(shelfFade(color.RGBA{3, 2, 8, 251}, 256, (shelfTop+28)/float64(topBar+28), false)),
		label:    upload(rampFade(color.RGBA{5, 3, 12, 238}, 128)),
		sheen:    upload(verticalFade(color.RGBA{255, 255, 255, 40}, 128, false)),
		wall:     upload(backdrop(color.RGBA{22, 15, 38, 255}, color.RGBA{7, 5, 14, 255}, 128)),
	}, nil
}

func (g *grid) close() {}

func all(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

func (g *grid) id(at int) int { return g.view[at] }

// chosen is the game the cursor is on, or -1 when the search has left nothing to choose.
func (g *grid) chosen() int {
	if len(g.view) == 0 {
		return -1
	}
	return g.view[min(max(g.at, 0), len(g.view)-1)]
}

// find narrows the shelf. The game under the cursor keeps it if it is still there: moving the
// cursor out from under somebody as they type is the one thing a search must not do.
func (g *grid) find(query string) {
	was := g.chosen()
	g.query = query
	g.view = filter(g.games, query)

	g.at = 0
	for i, id := range g.view {
		if id == was {
			g.at = i
			break
		}
	}
	g.scroll = g.wantScroll()
	if id := g.chosen(); id >= 0 {
		g.was, g.mix = id, 1
	}
}

// search shuts the bar with clear to put the whole shelf back, without it to keep what was found.
func (g *grid) search(open, clear bool) {
	g.searching = open
	if clear {
		g.find("")
	}
}

func (g *grid) typed(r rune) { g.find(g.query + string(r)) }

func (g *grid) backspace() {
	if q := []rune(g.query); len(q) > 0 {
		g.find(string(q[:len(q)-1]))
	}
}

func (g *grid) px(n float32) float32 { return n * g.ui }

func (g *grid) rows() int { return (len(g.view) + g.cols - 1) / g.cols }

func (g *grid) visibleRows() float32 {
	return (g.area.h + g.px(gap)) / (g.tileH + g.px(gap))
}

// move runs along the catalogue with left and right and jumps a whole row with up and down, which
// on a lattice of equal tiles lands where the eye expects.
func (g *grid) move(dx, dy int) {
	at := g.at + dx + dy*g.cols
	if at >= 0 && at < len(g.view) && at != g.at {
		g.was, g.mix = g.chosen(), 0
		g.at = at
		g.picked = g.clock
	}
}

// step advances everything that moves. The rates are per second, so they hold whether the screen
// runs at sixty or a hundred and forty.
func (g *grid) step(dt float64) {
	g.clock += dt

	toward := float32(0)
	if g.page != pageShelf {
		toward = 1
	}
	g.open += (toward - g.open) * ease(10, dt)

	g.collectRun()
	g.collectInstall()

	g.scroll += (g.wantScroll() - g.scroll) * ease(7, dt)
	g.mix += (1 - g.mix) * ease(3.2, dt)
	g.loadVisible()

	here := g.chosen()
	for i := range g.lit {
		want := float32(0)
		if i == here {
			want = 1
		}
		g.lit[i] += (want - g.lit[i]) * ease(11, dt)
	}
	if here < 0 {
		return
	}

	if want := g.hues[here]; want != [3]float32{} {
		t := ease(2.5, dt)
		for i := range g.ambient {
			g.ambient[i] += (want[i] - g.ambient[i]) * t
		}
	}

	// Slower than the tiles brighten, so the eye follows the light rather than finding it arrived.
	x, y, w, h := g.tileAt(g.at)
	want := rect{x, y, w, h}
	if g.halo.w == 0 {
		g.halo = want
	}
	g.halo = g.halo.towards(want, ease(9, dt))
}

func (g *grid) collectRun() {
	select {
	case err := <-g.done:
		g.running, g.runErr, g.done = false, err, nil
		if g.aside != nil {
			g.aside(false)
		}
	default:
	}
}

// collectInstall asks for the game's state and its cover again: what an installation leaves behind
// is a game in a different state with, very often, a cover it did not have a minute ago.
func (g *grid) collectInstall() {
	select {
	case err := <-g.installed:
		g.installing, g.installErr, g.installed, g.cancel = false, err, nil, nil
		if id := g.chosen(); id >= 0 {
			g.state[id] = g.layout.InstallState(g.games[id])
			g.loaded[id] = false
			g.covers[id], g.blurred[id] = texture{}, texture{}
			delete(g.disk, id)
			g.cover(id)
		}
	default:
	}
}

// settleAnimations puts everything at rest, for a frame drawn to a file: half an animation in a
// picture says nothing about either end of it.
func (g *grid) settleAnimations() {
	g.open = 0
	if g.page != pageShelf {
		g.open = 1
	}
	for i := range g.lit {
		g.lit[i] = 0
	}
	g.shown = -10
	g.clock, g.picked = 0, 0
	here := g.chosen()
	if here < 0 {
		return
	}
	g.lit[here] = 1
	g.ambient = g.hues[here]
	g.was, g.mix = here, 1
	x, y, w, h := g.tileAt(g.at)
	g.halo = rect{x, y, w, h}
}

func (g *grid) settle() { g.scroll = g.wantScroll() }

// wantScroll only moves when the choice would be off the top or the bottom, so walking along a
// visible row leaves the picture still.
func (g *grid) wantScroll() float32 {
	if g.cols == 0 {
		return 0
	}
	row := float32(g.at / g.cols)
	switch {
	case row < g.scroll:
		return row
	case row > g.scroll+g.visibleRows()-1:
		return row - g.visibleRows() + 1
	}
	return g.scroll
}

// loadVisible decodes the covers on screen and no others: reading one means opening a WAD or
// unzipping a pk3 of a few hundred megabytes.
func (g *grid) loadVisible() {
	first := max(int(g.scroll)-1, 0) * g.cols
	last := min(first+(int(g.visibleRows())+3)*g.cols, len(g.view))
	for i := first; i < last; i++ {
		g.cover(g.id(i))
	}
	g.cover(g.chosen())
	g.cover(g.was)
}

func (g *grid) cover(i int) {
	if i < 0 || i >= len(g.games) || g.loaded[i] {
		return
	}
	g.loaded[i] = true
	img := coverOf(g.games[i], g.layout)
	if img == nil {
		img = demoCover(i)
	}
	g.covers[i] = upload(img)
	g.blurred[i] = upload(soften(img, 96))
	g.hues[i] = dominant(img)
}

func (g *grid) loadEveryCover() {
	for i := range g.games {
		g.cover(i)
	}
}

// frame measures, advances and draws, in that order and in one place: advancing asks where a tile
// is, and that has no answer until the columns have been counted. Splitting the three across the
// caller came out as a division by zero on the first frame, twice.
func (g *grid) frame(w, h int, dt float64, still bool) {
	g.measure(w, h)
	if still {
		g.loadEveryCover()
		g.settle()
		g.settleAnimations()
	} else {
		g.step(dt)
	}
	g.draw(w, h)
}

func (g *grid) draw(w, h int) {
	fw, fh := float32(w), float32(h)
	gl.Viewport(0, 0, int32(w), int32(h))
	gl.Clear(gl.COLOR_BUFFER_BIT)

	// The shelf carries on being drawn under a page until the page has covered it, so the cover
	// travelling between the two has something to travel over.
	if g.open < 0.999 {
		g.shelf(fw, fh)
	}
	if g.open > 0.001 {
		switch g.overlay {
		case pageDetail:
			g.detail(fw, fh)
		case pageProblems:
			g.unread(fw, fh)
		}
	}

	g.prog.draw(card{tex: g.edges, x: 0, y: 0, w: fw, h: fh}, w, h)
	g.prog.draw(card{
		tex: g.speck, x: 0, y: 0, w: fw, h: fh,
		uv: [4]float32{0, 0, fw / 128, fh / 128}, fade: 0.035,
	}, w, h)
}

type rect struct{ x, y, w, h float32 }

func (r rect) towards(to rect, t float32) rect {
	return rect{
		r.x + (to.x-r.x)*t, r.y + (to.y-r.y)*t,
		r.w + (to.w-r.w)*t, r.h + (to.h-r.h)*t,
	}
}

// ease is the fraction of the remaining distance to cover in dt seconds, at the given rate per
// second. A rate written per frame is a rate that changes with the monitor.
func ease(rate, dt float64) float32 { return float32(1 - math.Exp(-rate*dt)) }

func clampf(v, lo, hi float32) float32 { return min(max(v, lo), hi) }

// zoom narrows a piece of a picture towards its middle. Above one would ask for texture that is
// not there.
func zoom(uv [4]float32, by float32) [4]float32 {
	w, h := uv[2]*by, uv[3]*by
	return [4]float32{uv[0] + (uv[2]-w)/2, uv[1] + (uv[3]-h)/2, w, h}
}

// cover is the part of a picture that fills a rectangle of the given shape without stretching it.
func cover(picture, slot float32) [4]float32 { return coverAt(picture, slot, 0.5) }

// coverAt says where the crop comes from: 0 keeps the top, 1 the bottom, 0.5 the middle.
func coverAt(picture, slot, bias float32) [4]float32 {
	if picture > slot {
		w := slot / picture
		return [4]float32{(1 - w) * bias, 0, w, 1}
	}
	h := picture / slot
	return [4]float32{0, (1 - h) * bias, 1, h}
}

// humanSize repeats what the terminal interface does rather than sharing it: the two front ends
// are meant not to depend on each other.
func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for x := n / unit; x >= unit; x /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGT"[exp])
}

func wrap(text string, cols int) []string {
	if cols < 8 {
		return nil
	}
	var lines []string
	line := ""
	for _, w := range strings.Fields(text) {
		switch {
		case line == "":
			line = w
		case len(line)+1+len(w) <= cols:
			line += " " + w
		default:
			lines = append(lines, line)
			line = w
		}
		if len(lines) == 12 {
			return lines
		}
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}
