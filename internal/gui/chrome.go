package gui

import (
	"fmt"
	"image/color"
	"math"
	"strings"

	"broom/internal/store"
)

func (g *grid) header(w float32) {
	y := g.px(topBar) / 2

	d := g.px(22)
	g.fill(g.px(side), y-d/2, d, d, g.px(6), g.ambientOr(accent), 1)

	// A short word in capitals at this size needs its letters opened out or it reads as one shape.
	mark := g.labels.get("BROOM", display, float64(g.px(26)), ink, float64(g.px(7)))
	g.blit(mark, g.px(side)+d+g.px(16), y-float32(mark.base)+float32(mark.h)*0.14)

	a := g.ambientOr(accent)
	hot := color.RGBA{uint8(a[0] * 255), uint8(a[1] * 255), uint8(a[2] * 255), 255}
	ln := g.labels.get(fmt.Sprintf("%d", min(g.at+1, len(g.view))), semibold, float64(g.px(17)), hot, 0)
	la := g.labels.get(fmt.Sprintf(" / %d", len(g.view)), semibold, float64(g.px(17)), faded, 0)
	right := float32(g.screenW) - g.px(side) - float32(la.w) - float32(ln.w)
	g.blitOn(ln, right, y)
	g.blitOn(la, right+float32(ln.w), y)

	// A file the catalogue could not read costs a game that is not on the shelf, so it is counted
	// where the games are; a search left standing is state nobody can see otherwise.
	switch {
	case len(g.problems) > 0:
		word := "unread"
		if !g.searching && g.query == "" {
			word = fmt.Sprintf("%d unread", len(g.problems))
		}
		g.badge(word, right, y, [3]float32{0.86, 0.26, 0.26}, 0.85,
			color.RGBA{255, 233, 233, 255})
	case g.query != "" && !g.searching:
		g.badge(short(g.query, 28), right, y, g.ambientOr(accent), 0.30,
			color.RGBA{242, 240, 250, 255})
	}

	g.fill(g.px(side), g.px(topBar)-g.px(1), w-g.px(side)*2, g.px(1), 0, [3]float32{1, 1, 1}, 0.10)
}

func (g *grid) badge(text string, right, mid float32, fill [3]float32, alpha float32, ink color.RGBA) {
	l := g.labels.get(strings.ToUpper(text), semibold, float64(g.px(smallSize)), ink, float64(g.px(1.1)))
	w := float32(l.w) + g.px(26)
	x := right - w - g.px(18)
	g.fill(x, mid-g.px(15), w, g.px(30), g.px(15), fill, alpha)
	g.blitOn(l, x+g.px(13), mid)
}

// hero is at the foot and not down one side because the covers are the content: a column of
// writing beside them would cost a whole tile's width to say six words.
func (g *grid) hero(w, h float32) {
	here := g.chosen()
	if here < 0 {
		return
	}
	game := g.games[here]
	x := g.px(side)
	y := h - g.px(heroH) + g.px(16)

	g.fill(x, y+g.px(6), g.px(4), g.px(52), g.px(2), g.ambientOr(accent), 1)

	x += g.px(20)
	// Inter Display at this size wants its letters closed up, or a long title reads as a row of
	// separate capitals rather than as words.
	size, track := float64(g.px(titleSize)), float64(-g.px(1.2))
	name := g.labels.fit(game.Name, display, size, track, w-x-g.px(side))
	g.blitFrom(g.labels.get(name, display, size, ink, track), x, y-g.px(14), 1)

	cx, cy := x, y+g.px(66)
	for i, f := range g.facts(here, true) {
		hot := i == 0 && g.state[here] == store.Installed
		cx += g.chip(f, cx, cy, hot, 1) + g.px(9)
	}

	// The search takes this line when it is open: somebody typing is reading what they have typed.
	if g.searching {
		return
	}
	end := g.keys(w, h)
	if d := strings.Join(strings.Fields(game.Description), " "); d != "" {
		size := float64(g.px(bodySize))
		text := g.labels.fit(d, regular, size, 0, end-g.px(32)-x)
		g.blitFrom(g.labels.get(text, regular, size, soft, 0), x, y+g.px(108), 1)
	}
}

// chip returns how wide it came out, so the next one knows where it starts.
func (g *grid) chip(text string, x, y float32, hot bool, fade float32) float32 {
	l := g.labels.get(strings.ToUpper(text), semibold, float64(g.px(smallSize)),
		color.RGBA{242, 240, 250, 255}, float64(g.px(1.1)))
	pad, height := g.px(13), g.px(30)
	width := float32(l.w) + pad*2

	fill, alpha := [3]float32{1, 1, 1}, float32(0.12)
	if hot {
		fill, alpha = g.ambientOr(accent), 0.30
	}
	g.fill(x, y, width, height, height/2, fill, alpha*fade)
	g.blitFade(l, x+pad, y+height/2-float32(l.base)+float32(l.h)*0.16, fade)
	return width
}

// keys draws the keys as keys, which is the one convention that says "press this" without writing
// "press". The key that shows the unread files is offered only when there are some. It returns
// where they begin, which is where the description has to stop.
func (g *grid) keys(w, h float32) float32 {
	size := float64(g.px(smallSize))
	pale := color.RGBA{244, 242, 252, 255}

	pieces := [][2]string{{"↑ ↓ ← →", "move"}, {"s", "find"}}
	if len(g.problems) > 0 {
		pieces = append(pieces, [2]string{"p", "unread"})
	}
	pieces = append(pieces, [2]string{"esc", "quit"})

	var total float32
	caps := make([]float32, len(pieces))
	for i, p := range pieces {
		k := g.labels.get(p[0], semibold, size, pale, float64(g.px(0.6)))
		t := g.labels.get(p[1], regular, size, faded, 0)
		caps[i] = float32(k.w) + g.px(20)
		total += caps[i] + g.px(9) + float32(t.w) + g.px(26)
	}

	left := w - g.px(side) - total + g.px(26)
	x := left
	y := h - g.px(heroH) + g.px(122)
	height := g.px(28)
	for i, p := range pieces {
		g.fill(x, y, caps[i], height, g.px(7), [3]float32{1, 1, 1}, 0.14)
		k := g.labels.get(p[0], semibold, size, pale, float64(g.px(0.6)))
		g.blitOn(k, x+(caps[i]-float32(k.w))/2, y+height/2)

		t := g.labels.get(p[1], regular, size, faded, 0)
		g.blitOn(t, x+caps[i]+g.px(9), y+height/2)
		x += caps[i] + g.px(9) + float32(t.w) + g.px(26)
	}
	return left
}

// searchBar takes the line the description was on rather than one of its own, so opening it does
// not reshuffle the shelf above.
func (g *grid) searchBar(w, h float32) {
	a := g.ambientOr(accent)
	bar := rect{g.px(side), h - g.px(74), w - g.px(side)*2, g.px(46)}

	in := g.px(2)
	g.fill(bar.x, bar.y, bar.w, bar.h, bar.h/2, a, 0.85)
	g.fill(bar.x+in, bar.y+in, bar.w-in*2, bar.h-in*2, bar.h/2-in,
		[3]float32{0.045, 0.03, 0.085}, 0.97)

	pad, mid := g.px(24), bar.y+bar.h/2
	small := float64(g.px(smallSize))

	lbl := g.labels.get("FIND", semibold, small, g.lit3(a), float64(g.px(2)))
	g.blitOn(lbl, bar.x+pad, mid)
	x := bar.x + pad + float32(lbl.w) + g.px(20)

	if g.query != "" {
		q := g.labels.get(g.query, semibold, float64(g.px(20)), ink, 0)
		g.blitOn(q, x, mid)
		x += float32(q.w)
	}

	// A blink, not a pulse: a pulse reads as decoration.
	if math.Mod(g.clock, 1.05) < 0.62 {
		g.fill(x+g.px(3), mid-g.px(14), g.px(2.5), g.px(28), g.px(1.2), [3]float32{1, 1, 1}, 0.9)
	}

	count, tint := fmt.Sprintf("%d OF %d", len(g.view), len(g.games)), faded
	if len(g.view) == 0 {
		count, tint = "NO MATCH", g.lit3(a)
	}
	c := g.labels.get(count, semibold, small, tint, float64(g.px(1.4)))
	g.blitOn(c, bar.x+bar.w-pad-float32(c.w), mid)
}

func (g *grid) nothing(w, h float32) {
	mid := g.area.y + g.area.h/2
	l := g.labels.get("Nothing matches "+short(g.query, 40), display, float64(g.px(30)), faded, 0)
	g.blit(l, (w-float32(l.w))/2, mid-float32(l.h)/2)
}

// lit3 lifts the colour of the light until a word set in it stays a word: one taken from a dark
// cover makes a fine glow and unreadable text.
func (g *grid) lit3(a [3]float32) color.RGBA {
	up := func(v float32) uint8 { return uint8(clampf(0.45+v*0.55, 0, 1) * 255) }
	return color.RGBA{up(a[0]), up(a[1]), up(a[2]), 255}
}

func (g *grid) fill(x, y, w, h, radius float32, c [3]float32, alpha float32) {
	g.prog.draw(card{
		tex: g.flat, x: x, y: y, w: w, h: h, radius: radius, colour: c, fade: alpha,
	}, g.screenW, g.screenH)
}

func (g *grid) blit(l label, x, y float32) { g.blitFade(l, x, y, 1) }

func (g *grid) blitFade(l label, x, y, fade float32) {
	g.prog.draw(card{
		tex: l.tex, x: x, y: y, w: float32(l.w), h: float32(l.h), fade: fade,
	}, g.screenW, g.screenH)
}

// blitFrom starts the letters at x, not the empty edge around them: lines of different sizes would
// not line up otherwise.
func (g *grid) blitFrom(l label, x, y, fade float32) { g.blitFade(l, x-float32(l.pad), y, fade) }

// blitOn centres a label on a line rather than hanging it from its top.
func (g *grid) blitOn(l label, x, mid float32) {
	g.blit(l, x, mid-float32(l.base)+float32(l.h)*0.16)
}

func (g *grid) ambientOr(fallback color.RGBA) [3]float32 {
	if g.ambient != [3]float32{} {
		return g.ambient
	}
	return [3]float32{float32(fallback.R) / 255, float32(fallback.G) / 255, float32(fallback.B) / 255}
}

// facts takes withAuthor because the shelf has nowhere else to say who made it and the game's own
// page has a line for it already.
func (g *grid) facts(at int, withAuthor bool) []string {
	game := g.games[at]
	out := []string{g.state[at].String()}
	if key := game.IWADKey(); key != "" {
		out = append(out, "IWAD "+key)
	}
	if n, complete := game.Download(); n > 0 && g.state[at] != store.Installed {
		size := humanSize(n)
		if !complete {
			size = "at least " + size
		}
		out = append(out, size)
	}
	if a := strings.TrimSpace(game.Author); a != "" && withAuthor {
		out = append(out, short(a, 40))
	}
	return out
}
