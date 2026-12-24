package gui

import (
	"fmt"
	"image/color"
	"path/filepath"
	"strings"
)

// unread lists the catalogue files that could not be read. Each one is a game missing from the
// shelf, which is the one kind of fault that looks like nothing at all.
func (g *grid) unread(w, h float32) {
	t := clampf(g.open*1.45, 0, 1)
	g.prog.draw(card{tex: g.wall, x: 0, y: 0, w: w, h: h, fade: t}, g.screenW, g.screenH)
	g.prog.draw(card{tex: g.dark, x: 0, y: 0, w: w, h: h, fade: t * 0.55}, g.screenW, g.screenH)

	fade := clampf((g.open-0.35)/0.65, 0, 1)
	if fade <= 0.01 {
		return
	}
	g.pageHead(w, fade)

	x := g.px(side)
	y := g.px(topBar) + g.px(60)
	cols := func(size float32) int { return max(int((w-x*2)/(size*0.5)), 20) }

	g.blitFade(g.labels.get("Not read", display, float64(g.px(46)), ink, float64(-g.px(1.2))), x, y, fade)
	y += g.px(72)

	what := fmt.Sprintf("%d files in the catalogue could not be read. Each one is a game that is "+
		"not on the shelf.", len(g.problems))
	if len(g.problems) == 1 {
		what = "One file in the catalogue could not be read. It is a game that is not on the shelf."
	}
	for _, line := range wrap(what, cols(g.px(18))) {
		g.blitFade(g.labels.get(line, regular, float64(g.px(18)), soft, 0), x, y, fade)
		y += g.px(28)
	}
	y += g.px(30)

	const most = 7
	for i, p := range g.problems {
		if i == most {
			l := g.labels.get(fmt.Sprintf("and %d more", len(g.problems)-most),
				semibold, float64(g.px(18)), faded, 0)
			g.blitFade(l, x, y, fade)
			return
		}
		name := g.labels.get(filepath.Base(p.Path), semibold, float64(g.px(21)),
			color.RGBA{255, 235, 235, 255}, 0)
		g.blitFade(name, x, y, fade)
		y += g.px(32)
		y = g.faults(p.Err, x+g.px(20), y, cols(g.px(16)), fade) + g.px(22)
	}
}

// faults puts one complaint per line: a file can break several rules at once and the errors arrive
// joined by newlines, which run together into a sentence that says neither.
func (g *grid) faults(err error, x, y float32, cols int, fade float32) float32 {
	const most = 4
	shown := 0
	for _, fault := range strings.Split(err.Error(), "\n") {
		if fault = strings.TrimSpace(fault); fault == "" {
			continue
		}
		for _, line := range wrap(fault, cols) {
			if shown == most {
				return y
			}
			g.blitFade(g.labels.get(line, regular, float64(g.px(16)), faded, 0), x, y, fade)
			y += g.px(24)
			shown++
		}
	}
	return y
}
