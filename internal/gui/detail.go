package gui

import (
	"fmt"
	"image/color"
	"io/fs"
	"path/filepath"
	"strings"

	"broom/internal/catalog"
	"broom/internal/engine"
	"broom/internal/store"
)

const (
	artWidth = 0.52 // how much of the page across the cover takes
	buttonH  = 66
	rowH     = 34
	labelCol = 168 // how far the values in the table sit from their labels
)

// detail is a move and not a cut: the cover travels from the tile it was in to the place it takes
// here, so the eye keeps hold of the thing it was looking at.
func (g *grid) detail(w, h float32) {
	id := g.chosen()
	if id < 0 {
		return
	}
	game := g.games[id]

	// The background comes up faster than the page, so the shelf is out of sight by the time the
	// cover has finished travelling and nothing shows through the writing.
	veil := clampf(g.open*1.45, 0, 1)
	g.prog.draw(card{tex: g.wall, x: 0, y: 0, w: w, h: h, fade: veil}, g.screenW, g.screenH)
	if b := g.blurred[id]; b.id != 0 {
		g.prog.draw(card{
			tex: b, x: 0, y: 0, w: w, h: h,
			uv:   zoom(cover(float32(b.w)/float32(b.h), w/h), 0.94),
			blur: 0.3, dim: 0.78, fade: veil,
		}, g.screenW, g.screenH)
	}

	pad, top := g.px(side), g.px(topBar)
	artW := (w - pad*2) * artWidth
	artH := artW / tileRatio
	block := artH + g.px(34) + g.px(buttonH) + g.px(56)
	art := rect{pad, top + max((h-top-pad-block)/2, g.px(20)), artW, artH}

	g.travelling(id, art)

	// Everything else waits for the cover to be most of the way here, then comes up together.
	fade := clampf((g.open-0.45)/0.55, 0, 1)
	if fade <= 0.01 {
		return
	}
	g.pageHead(w, fade)
	g.button(rect{art.x, art.y + art.h + g.px(34), max(artW*0.54, g.px(300)), g.px(buttonH)}, id, fade)
	g.pageText(rect{art.x + artW + g.px(60), art.y, w - pad*2 - artW - g.px(60), h}, id, game, fade)
}

// travelling draws the cover between the tile it came from and the place it is going. It never
// fades in: it was already on screen.
func (g *grid) travelling(id int, art rect) {
	g.cover(id)
	tex := g.covers[id]
	if tex.id == 0 {
		return
	}
	from := art
	if x, y, tw, th := g.grown(g.at); tw > 0 {
		from = rect{x, y, tw, th}
	}
	at := from.towards(art, ease3(g.open))
	r := g.px(corner)
	a := g.ambientOr(accent)

	g.prog.draw(card{
		tex: g.dark, x: at.x + g.px(4), y: at.y + g.px(18), w: at.w, h: at.h,
		radius: r, glow: g.px(40), fade: 0.7,
	}, g.screenW, g.screenH)
	g.prog.draw(card{
		tex: tex, x: at.x, y: at.y, w: at.w, h: at.h, radius: r,
		uv: cover(float32(tex.w)/float32(tex.h), at.w/at.h), crisp: true,
		border: [4]float32{a[0], a[1], a[2], g.px(3)},
	}, g.screenW, g.screenH)
	g.prog.draw(card{
		tex: g.sheen, x: at.x, y: at.y, w: at.w, h: at.h, radius: r,
	}, g.screenW, g.screenH)
}

// button says the state of the game read back as an instruction, and when there is nothing it can
// do it says why rather than sitting there greyed out with no explanation.
func (g *grid) button(r rect, id int, fade float32) {
	label, note, live := "START", "↵ start", true
	frac := float32(-1) // not a progress bar unless something is coming down

	switch {
	case g.installing:
		label, note, frac = g.fetching()

	case g.state[id] != store.Installed:
		// No engine is needed to fetch a game, so a machine without one can still fill its shelf.
		label, note = "INSTALL", "↵ install"
		if n, complete := g.games[id].Download(); n > 0 {
			size := humanSize(n)
			if !complete {
				size = "at least " + size
			}
			note = "↵ install  ·  " + size + " to fetch"
		}
		if g.installErr != nil {
			note = short(g.installErr.Error(), 78)
		}

	case g.engErr != nil:
		label, note, live = "NO ENGINE", short(g.engErr.Error(), 78), false

	case g.running:
		label, note, live = "RUNNING", "the window is waiting for the game to finish", false

	case g.runErr != nil:
		note = short(g.runErr.Error(), 78)
	}

	fill, tint := g.lit3(g.ambientOr(accent)), color.RGBA{10, 7, 18, 255}
	alpha := float32(0.95)
	if !live {
		fill, tint, alpha = color.RGBA{255, 255, 255, 255}, faded, 0.13
	}
	rgb := [3]float32{float32(fill.R) / 255, float32(fill.G) / 255, float32(fill.B) / 255}

	if frac >= 0 {
		// The pill keeps its shape at nought per cent: a dot reads as a fault, not as a beginning.
		g.fill(r.x, r.y, r.w, r.h, r.h/2, [3]float32{1, 1, 1}, 0.13*fade)
		g.fill(r.x, r.y, max(r.w*frac, r.h), r.h, r.h/2, rgb, 0.9*fade)
		tint = color.RGBA{247, 245, 252, 255}
	} else {
		g.fill(r.x, r.y, r.w, r.h, r.h/2, rgb, alpha*fade)
	}

	l := g.labels.get(label, display, float64(g.px(22)), tint, float64(g.px(4)))
	g.blitFade(l, r.x+(r.w-float32(l.w))/2, r.y+r.h/2-float32(l.base)+float32(l.h)*0.16, fade)

	n := g.labels.get(short(note, 82), regular, float64(g.px(15)), faded, 0)
	g.blitFade(n, r.x, r.y+r.h+g.px(18), fade)
}

func (g *grid) fetching() (label, note string, frac float32) {
	g.progress.Lock()
	file, at, total := g.onFile, g.done64, g.total64
	g.progress.Unlock()

	if total <= 0 {
		return "FETCHING", "starting…  ·  esc stops", 0
	}
	frac = clampf(float32(at)/float32(total), 0, 1)
	return fmt.Sprintf("FETCHING %d%%", int(frac*100)),
		fmt.Sprintf("%s  ·  %s of %s  ·  esc stops", short(file, 40), humanSize(at), humanSize(total)),
		frac
}

func (g *grid) pageText(r rect, id int, game catalog.Game, fade float32) {
	y := r.y

	// The title takes as many lines as it needs: one set small because it is long reads as less
	// important than a short one, which is backwards.
	size := float64(g.px(58))
	for _, line := range wrap(game.Name, max(int(r.w/float32(size*0.5)), 8)) {
		g.blitFade(g.labels.get(line, display, size, ink, float64(-g.px(1.4))), r.x, y, fade)
		y += float32(size) * 1.12
		if y > r.y+float32(size)*2.4 {
			break
		}
	}
	y += g.px(8)

	if a := strings.TrimSpace(game.Author); a != "" {
		g.blitFade(g.labels.get(a, semibold, float64(g.px(19)), faded, 0), r.x, y, fade)
		y += g.px(38)
	}

	y += g.px(10)
	x := r.x
	for i, f := range g.facts(id, false) {
		hot := i == 0 && g.state[id] == store.Installed
		x += g.chip(f, x, y, hot, fade) + g.px(9)
	}
	y += g.px(58)

	if d := strings.TrimSpace(game.Description); d != "" {
		s := float64(g.px(18))
		for i, line := range wrap(d, max(int(r.w/float32(s*0.5)), 12)) {
			if i == 5 {
				break
			}
			g.blitFade(g.labels.get(line, regular, s, soft, 0), r.x, y, fade)
			y += g.px(28)
		}
	}
	y += g.px(26)

	for _, row := range g.rowsFor(id, game) {
		g.row(r.x, y, r.w, row[0], row[1], fade)
		y += g.px(rowH)
	}
}

// rowsFor is what is true of the installation rather than of the game, which is why it is set as a
// table and not as prose.
func (g *grid) rowsFor(id int, game catalog.Game) [][2]string {
	iwad := game.IWADKey()
	if iwad == "" {
		iwad = "the game's own"
	}
	rows := [][2]string{
		{"ID", game.ID},
		{"IWAD", iwad},
		{"DIRECTORY", g.layout.Game(game.ID)},
		{"ON DISK", humanSize(g.disk[id])},
	}
	if n, complete := game.Download(); n > 0 && g.state[id] != store.Installed {
		size := humanSize(n)
		if !complete {
			size = "at least " + size
		}
		rows = append(rows, [2]string{"DOWNLOAD", size})
	}
	if files := game.InstalledFiles(); len(files) > 0 {
		names := make([]string, 0, len(files))
		for _, f := range files {
			names = append(names, filepath.Base(f.Path))
		}
		rows = append(rows, [2]string{"FILES", strings.Join(names, ", ")})
	}

	command := "no engine found"
	if g.engErr == nil {
		command = engine.Quote(g.eng.Argv(game, g.layout))
	}
	return append(rows, [2]string{"COMMAND", command})
}

func (g *grid) row(x, y, w float32, label, value string, fade float32) {
	g.blitFade(g.labels.get(label, semibold, float64(g.px(12)), faded, float64(g.px(1.6))),
		x, y+g.px(4), fade)

	room := int((w - g.px(labelCol)) / float32(g.px(17)*0.52))
	v := g.labels.get(short(value, max(room, 8)), regular, float64(g.px(17)), ink, 0)
	g.blitFade(v, x+g.px(labelCol), y, fade)
}

// diskUsage counts an unreadable directory as nothing: the number is a courtesy, not a fact
// anything depends on.
func diskUsage(dir string) int64 {
	var n int64
	filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			n += info.Size()
		}
		return nil
	})
	return n
}
