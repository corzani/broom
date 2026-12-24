package gui

import (
	"image/color"
	"math"

	"github.com/go-gl/gl/v3.3-core/gl"

	"broom/internal/store"
)

// measure runs every frame because the window can be resized under it, and the answer is cheap.
func (g *grid) measure(w, h int) {
	g.screenW, g.screenH = w, h
	g.ui = clampf(float32(h)/refHeight, 0.8, 2.6)

	g.area = rect{
		x: g.px(side),
		y: g.px(topBar),
		w: float32(w) - g.px(side)*2 - g.px(gutter),
		h: float32(h) - g.px(topBar) - g.px(heroH) - g.px(shelfEnd),
	}

	n := max(len(g.view), 1)
	g.cols = min(wantCols, n)
	for g.cols > 1 && (g.area.w-float32(g.cols-1)*g.px(gap))/float32(g.cols) < g.px(tileMin) {
		g.cols--
	}

	g.tileW = (g.area.w - float32(g.cols-1)*g.px(gap)) / float32(g.cols)
	g.tileH = g.tileW / tileRatio

	rows := float32(g.rows())
	total := rows*g.tileH + (rows-1)*g.px(gap)
	g.top = g.area.y
	if total <= g.area.h {
		g.top = g.area.y + (g.area.h-total)/2
	}
}

func (g *grid) shelf(fw, fh float32) {
	w, h := g.screenW, g.screenH
	g.backdrop(fw, fh)
	g.light()

	// Cut a whole fade below the foot of the well: the fade drawn over it afterwards is what a row
	// carrying on past the bottom disappears into, and cutting at the foot itself leaves a row of
	// covers sliced off with a razor.
	top := g.px(topBar - shelfTop)
	bottom := g.area.y + g.area.h + g.px(shelfEnd)
	g.clipTo(rect{0, top, fw, bottom - top})
	for i := range g.view {
		if i != g.at {
			g.tile(i)
		}
	}
	if len(g.view) > 0 {
		g.tile(g.at) // last, so it sits above its neighbours while it is larger than they are
	}
	g.unclip()

	g.prog.draw(card{tex: g.over, x: 0, y: 0, w: fw, h: g.px(topBar + 28)}, w, h)
	g.prog.draw(card{
		tex: g.under, x: 0, y: g.area.y + g.area.h, w: fw, h: fh - (g.area.y + g.area.h),
	}, w, h)

	g.scrollbar()
	g.header(fw)
	g.hero(fw, fh)

	if g.searching {
		g.searchBar(fw, fh)
	}
	if len(g.view) == 0 {
		g.nothing(fw, fh)
	}
}

// backdrop is the chosen cover filling the screen: shrunk, smoothed, darkened and drifting. Two
// draws, and the screen stops being a fixed background with pictures on it.
func (g *grid) backdrop(w, h float32) {
	g.prog.draw(card{tex: g.wall, x: 0, y: 0, w: w, h: h}, g.screenW, g.screenH)

	drift := 1 - 0.045*float32(0.5+0.5*math.Sin(g.clock*0.11))

	lean := [2]float32{}
	if g.halo.w > 0 {
		lean[0] = ((g.halo.x+g.halo.w/2)/w - 0.5) * 0.022
		lean[1] = ((g.halo.y+g.halo.h/2)/h - 0.5) * 0.014
	}

	show := func(i int, fade float32) {
		t := g.blurred[i]
		if t.id == 0 || fade <= 0.001 {
			return
		}
		uv := zoom(cover(float32(t.w)/float32(t.h), w/h), drift)
		uv[0] += lean[0] * uv[2]
		uv[1] += lean[1] * uv[3]
		g.prog.draw(card{
			tex: t, x: 0, y: 0, w: w, h: h, uv: uv,
			blur: 0.3, dim: 0.74, fade: fade,
		}, g.screenW, g.screenH)
	}
	show(g.was, 1)
	if here := g.chosen(); here >= 0 {
		show(here, g.mix)
	}

	r := w * 0.85
	g.prog.draw(card{
		tex: g.flat, x: w/2 - r, y: -r * 0.72, w: r * 2, h: r * 1.5,
		radius: r, glow: r * 0.9, fade: 0.11, colour: g.ambientOr(accent),
	}, g.screenW, g.screenH)
}

// clipTo turns the y over: OpenGL counts rows from the bottom of the window, everything here from
// the top.
func (g *grid) clipTo(r rect) {
	gl.Enable(gl.SCISSOR_TEST)
	gl.Scissor(int32(r.x), int32(float32(g.screenH)-(r.y+r.h)), int32(r.w), int32(r.h))
}

func (g *grid) unclip() { gl.Disable(gl.SCISSOR_TEST) }

func (g *grid) tileAt(i int) (x, y, w, h float32) {
	col, row := i%g.cols, i/g.cols
	x = g.area.x + float32(col)*(g.tileW+g.px(gap))
	y = g.top + (float32(row)-g.scroll)*(g.tileH+g.px(gap))
	return x, y, g.tileW, g.tileH
}

// grown is where a tile sits once it has been lit, which the shelf and the page have to agree on.
func (g *grid) grown(i int) (x, y, w, h float32) {
	x, y, w, h = g.tileAt(i)
	grow := g.lit[g.id(i)] * g.px(12)
	return x - grow, y - grow*0.62, w + grow*2, h + grow*1.24
}

// light breathes: a fixed glow becomes furniture within seconds.
func (g *grid) light() {
	if g.halo.w == 0 || g.chosen() < 0 {
		return
	}
	breath := 1 + 0.07*float32(math.Sin(g.clock*1.9))
	pad := g.px(34) * breath
	g.prog.draw(card{
		tex: g.flat, x: g.halo.x - pad, y: g.halo.y - pad*0.8,
		w: g.halo.w + pad*2, h: g.halo.h + pad*1.6,
		radius: g.px(corner) + pad, glow: g.px(90) * breath,
		fade: 0.55, colour: g.ambientOr(accent),
	}, g.screenW, g.screenH)
}

// arrival staggers the tiles when the shelf opens, a few hundredths of a second apart.
func (g *grid) arrival(i int) float32 {
	const stagger, span = 0.035, 0.45
	t := (g.clock - g.shown - float64(i)*stagger) / span
	switch {
	case t <= 0:
		return 0
	case t >= 1:
		return 1
	}
	return float32(1 - math.Pow(1-t, 3))
}

func (g *grid) tile(i int) {
	tex := g.covers[g.id(i)]
	if tex.id == 0 {
		return
	}
	x, y, w, h := g.grown(i)
	if y+h < 0 || y > float32(g.screenH) {
		return
	}
	in := g.arrival(i)
	if in <= 0 {
		return
	}
	rise := (1 - in) * g.px(30)
	shrink := (1 - in) * 0.06
	x, y = x+w*shrink/2, y+h*shrink/2+rise
	w, h = w*(1-shrink), h*(1-shrink)

	lit := g.lit[g.id(i)]
	r := g.px(corner)

	g.prog.draw(card{
		tex: g.dark, x: x + g.px(2), y: y + g.px(12), w: w, h: h,
		radius: r, glow: g.px(26), fade: in * (0.55 + 0.35*lit),
	}, g.screenW, g.screenH)

	// Only the chosen cover drifts: a shelf where every picture moves is one nobody can read.
	uv := cover(float32(tex.w)/float32(tex.h), w/h)
	if lit > 0.01 {
		uv = zoom(uv, 1-0.05*lit*float32(1-math.Exp(-(g.clock-g.picked)/3.5)))
	}

	// One border, two jobs: a hairline of white that separates a dark cover from a dark backdrop,
	// and the colour of the light at full strength once the tile is chosen.
	a := g.ambientOr(accent)
	g.prog.draw(card{
		tex: tex, x: x, y: y, w: w, h: h, radius: r, uv: uv, fade: in,
		dim: 0.46 * (1 - lit), grey: 0.55 * (1 - lit), crisp: true,
		border: [4]float32{
			1 + (a[0]-1)*lit, 1 + (a[1]-1)*lit, 1 + (a[2]-1)*lit,
			g.px(1.2) + g.px(2.4)*lit,
		},
		edge: 0.1 + 0.9*lit,
	}, g.screenW, g.screenH)

	g.prog.draw(card{
		tex: g.sheen, x: x, y: y, w: w, h: h, radius: r, fade: in * (0.55 + 0.45*lit),
	}, g.screenW, g.screenH)

	g.tileCaption(i, x, y, w, h, in, lit)
}

// tileCaption fades out exactly as the tile lights up: the band at the foot of the screen names
// the chosen one, and the one cover worth seeing whole is the one being looked at.
func (g *grid) tileCaption(i int, x, y, w, h, in, lit float32) {
	show := in * (1 - lit)
	if show < 0.02 {
		return
	}
	band := min(h*0.34, g.px(80))
	g.prog.draw(card{
		tex: g.label, x: x, y: y + h - band, w: w, h: band,
		radius: g.px(corner), fade: show * 0.92,
	}, g.screenW, g.screenH)

	pad := g.px(16)
	size := float64(g.px(tileName))
	base := y + h - g.px(24)

	dot := float32(0)
	if g.state[g.id(i)] == store.Installed {
		d := g.px(8)
		g.fill(x+pad, base-float32(size)*0.42, d, d, d/2, g.ambientOr(accent), show)
		dot = d + g.px(9)
	}

	room := int((w - pad*2 - dot) / float32(size*0.55))
	l := g.labels.get(short(g.games[g.id(i)].Name, room), semibold, size,
		color.RGBA{255, 255, 255, 226}, 0)
	g.blitFade(l, x+pad+dot, base-float32(l.base), show)
}

// scrollbar sits hard against the right rather than down the middle of the gutter: the chosen tile
// in the last column grows out of the shelf far enough to touch it there.
func (g *grid) scrollbar() {
	rows, shown := float32(g.rows()), g.visibleRows()
	if rows <= shown {
		return
	}
	x := g.area.x + g.area.w + g.px(gutter) - g.px(7)
	y, h := g.area.y, g.area.h
	g.fill(x, y, g.px(6), h, g.px(3), [3]float32{1, 1, 1}, 0.07)

	th := max(h*shown/rows, g.px(40))
	at := g.scroll / (rows - shown)
	g.fill(x, y+(h-th)*at, g.px(6), th, g.px(3), g.ambientOr(accent), 0.62)
}
