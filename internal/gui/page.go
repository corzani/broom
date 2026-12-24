package gui

import "image/color"

type page int

const (
	pageShelf page = iota
	pageDetail
	pageProblems
)

func (g *grid) show(p page) {
	switch p {
	case pageDetail:
		id := g.chosen()
		if id < 0 {
			return
		}
		if _, known := g.disk[id]; !known {
			g.disk[id] = diskUsage(g.layout.Game(g.games[id].ID))
		}
	case pageProblems:
		if len(g.problems) == 0 {
			return
		}
	}
	if p != pageShelf {
		g.overlay = p
	}
	g.page = p
}

// ease3 is quick away and slow into place, which is how something picked up and put down moves.
func ease3(t float32) float32 {
	u := 1 - t
	return 1 - u*u*u
}

func (g *grid) pageHead(w, fade float32) {
	y := g.px(topBar) / 2
	d := g.px(22)
	g.fill(g.px(side), y-d/2, d, d, g.px(6), g.ambientOr(accent), fade)

	mark := g.labels.get("BROOM", display, float64(g.px(26)), ink, float64(g.px(7)))
	g.blitFade(mark, g.px(side)+d+g.px(16), y-float32(mark.base)+float32(mark.h)*0.14, fade)

	size := float64(g.px(smallSize))
	k := g.labels.get("esc", semibold, size, color.RGBA{244, 242, 252, 255}, float64(g.px(0.6)))
	back := g.labels.get("back", regular, size, faded, 0)
	kw, height := float32(k.w)+g.px(20), g.px(28)
	x := w - g.px(side) - float32(back.w) - g.px(9) - kw

	g.fill(x, y-height/2, kw, height, g.px(7), [3]float32{1, 1, 1}, 0.14*fade)
	g.blitFade(k, x+(kw-float32(k.w))/2, y-float32(k.base)+float32(k.h)*0.16, fade)
	g.blitFade(back, x+kw+g.px(9), y-float32(back.base)+float32(back.h)*0.16, fade)
}
