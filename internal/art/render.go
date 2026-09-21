package art

import (
	"fmt"
	"image"
	"os"
	"strings"
)

// Blocks is the set of characters the picture is drawn with, which decides how many pixels fit in
// a character cell.
type Blocks int

const (
	// Half draws with "▀": one pixel wide and two tall per cell. Any font that has the box
	// drawing characters has it, so this is what works everywhere.
	Half Blocks = iota
	// Sextant draws with the U+1FB00 block: two pixels wide and three tall per cell, three times
	// the pixels of a half block in the same space. The glyphs only arrived with Unicode 13 in
	// 2020, so a font may not have them and the picture comes out as empty boxes.
	Sextant
)

// pixels is how many pixels of the picture go in a cell, across and down.
func (b Blocks) pixels() (w, h int) {
	if b == Sextant {
		return 2, 3
	}
	return 1, 2
}

// Options is what the terminal can be asked to draw.
type Options struct {
	// TrueColour asks for 24 bit colour instead of the 256 colour palette.
	TrueColour bool
	// Blocks is the character set to draw with.
	Blocks Blocks
}

// Terminal works out from the environment what the terminal takes. Colour is asked for with
// COLORTERM, which every terminal that has 24 bit colour sets. Sextants cannot be asked about:
// nothing tells a program which glyphs the font has, so they are used by default and
// BROOM_BLOCKS=half goes back to the half blocks when they come out as empty boxes.
func Terminal() Options {
	o := Options{Blocks: Sextant}
	switch os.Getenv("COLORTERM") {
	case "truecolor", "24bit":
		o.TrueColour = true
	}
	if os.Getenv("BROOM_BLOCKS") == "half" {
		o.Blocks = Half
	}
	return o
}

// ANSI draws the image as coloured text. A character cell can only be two colours, foreground and
// background, so the detail comes from the shape of the character between them: "▀" splits the
// cell in two, a sextant into six.
//
// The picture is drawn at the shape it was meant to be seen at, not at the shape its pixels
// suggest: see aspectHeight. A 320x200 title screen on 80 columns comes out 80x30, which is 4:3.
func ANSI(img image.Image, cols int, o Options) string {
	if img == nil || cols <= 0 {
		return ""
	}
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return ""
	}
	rows := rowsFor(b, cols)
	pw, ph := o.Blocks.pixels()
	grid := image.Pt(cols*pw, rows*ph)

	var out strings.Builder
	var lastFg, lastBg string
	for row := range rows {
		for col := range cols {
			fg, bg, r := cell(img, col, row, grid, o.Blocks)

			// Repeating a colour that is already set is the bulk of the output on a picture with
			// flat areas, and a title screen is mostly flat areas. A character that uses only one
			// of the two colours leaves the other one alone for the same reason.
			if r != ' ' {
				if e := escape(38, fg, o.TrueColour); e != lastFg {
					out.WriteString(e)
					lastFg = e
				}
			}
			if r != '█' {
				if e := escape(48, bg, o.TrueColour); e != lastBg {
					out.WriteString(e)
					lastBg = e
				}
			}
			out.WriteRune(r)
		}
		out.WriteString("\x1b[0m")
		lastFg, lastBg = "", ""
		if row < rows-1 {
			out.WriteByte('\n')
		}
	}
	return out.String()
}

// cell picks the two colours and the character that stand for one cell of the picture.
func cell(img image.Image, col, row int, grid image.Point, blocks Blocks) (fg, bg [3]uint8, r rune) {
	if blocks != Sextant {
		top := sample(img, col, row*2, grid.X, grid.Y)
		return top, sample(img, col, row*2+1, grid.X, grid.Y), '▀'
	}
	var px [6][3]uint8
	for i := range px {
		px[i] = sample(img, col*2+i%2, row*3+i/2, grid.X, grid.Y)
	}
	bits, fg, bg := split(px)
	return fg, bg, sextant(bits)
}

// split sorts the six pixels of a sextant cell into the ones drawn in the foreground and the ones
// left to the background, and averages each group into the colour it is drawn with.
//
// The cut is made along the channel that varies the most across the cell, at the middle of its
// range. That is what tells apart the two things a cell usually straddles — an edge between a
// light and a dark area, or between two hues — without having to cluster properly: with six
// samples and a colour budget of two, anything cleverer buys nothing that shows on screen.
func split(px [6][3]uint8) (bits int, fg, bg [3]uint8) {
	ch, lo, hi := widest(px)
	mid := (int(lo) + int(hi)) / 2

	var on, off [3]uint32
	var n int
	for i, p := range px {
		if int(p[ch]) > mid {
			bits |= 1 << i
			n++
			on[0], on[1], on[2] = on[0]+uint32(p[0]), on[1]+uint32(p[1]), on[2]+uint32(p[2])
			continue
		}
		off[0], off[1], off[2] = off[0]+uint32(p[0]), off[1]+uint32(p[1]), off[2]+uint32(p[2])
	}

	// A flat cell has everything on one side of the cut. Both colours are then the same, so the
	// character drawn over them does not matter.
	switch n {
	case 0:
		bg = mean(off, 6)
		return 0, bg, bg
	case 6:
		fg = mean(on, 6)
		return 0b111111, fg, fg
	}
	return bits, mean(on, n), mean(off, 6-n)
}

// widest is the colour channel that spans the most across the cell, with the ends of its range.
func widest(px [6][3]uint8) (ch int, lo, hi uint8) {
	for c := range 3 {
		l, h := px[0][c], px[0][c]
		for _, p := range px[1:] {
			if p[c] < l {
				l = p[c]
			}
			if p[c] > h {
				h = p[c]
			}
		}
		if h-l >= hi-lo {
			ch, lo, hi = c, l, h
		}
	}
	return ch, lo, hi
}

func mean(sum [3]uint32, n int) [3]uint8 {
	d := uint32(n)
	return [3]uint8{uint8(sum[0] / d), uint8(sum[1] / d), uint8(sum[2] / d)}
}

// sextant is the character that fills the given positions of a cell, numbered
//
//	1 2
//	3 4
//	5 6
//
// with position 1 in the lowest bit. The block at U+1FB00 counts up in that order but leaves out
// the four shapes Unicode already had: the empty cell, the full block and the two half blocks
// standing for a whole column, so those are taken from where they have always been.
func sextant(bits int) rune {
	const (
		left  = 0b010101 // positions 1, 3, 5
		right = 0b101010 // positions 2, 4, 6
	)
	switch bits {
	case 0:
		return ' '
	case left:
		return '▌'
	case right:
		return '▐'
	case 0b111111:
		return '█'
	}
	n := bits
	if bits > left {
		n--
	}
	if bits > right {
		n--
	}
	return rune(0x1FB00 + n - 1)
}

// aspectHeight is the height the picture was meant to be seen at. The 320x200 and 640x400 modes
// were shown on a 4:3 screen, so their pixels were not square but a fifth taller than they were
// wide. Drawing them square squashes the picture, and that is the first thing that looks wrong
// about a title screen. Anything already in 4:3, like a 400x300 mod, is left alone.
func aspectHeight(b image.Rectangle) int {
	if b.Dx()*5 == b.Dy()*8 {
		return b.Dy() * 6 / 5
	}
	return b.Dy()
}

// rowsFor is how many lines the picture takes at that width. A cell is about twice as tall as it
// is wide, whatever is drawn inside it, so the shape of the picture on screen does not depend on
// the characters used.
func rowsFor(b image.Rectangle, cols int) int {
	if rows := cols * aspectHeight(b) / (2 * b.Dx()); rows > 1 {
		return rows
	}
	return 1
}

// Fit returns the width at which the picture fits inside cols by rows, which is the width asked
// for unless that would make it too tall.
func Fit(img image.Image, cols, rows int) int {
	if img == nil || cols <= 0 || rows <= 0 {
		return 0
	}
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return 0
	}
	if w := 2 * rows * b.Dx() / aspectHeight(b); w < cols {
		return w
	}
	return cols
}

// sample is the average of the pixels that fall in cell (x, y) of a grid w by h.
//
// Averaging, not nearest neighbour: on a title screen shrunk to a corner of the screen each cell
// covers hundreds of pixels, and keeping one of them at random gives noise rather than a small
// picture. Nearest is right when enlarging pixel art — and it still happens here, because when
// the grid is finer than the picture each cell covers a single pixel.
func sample(img image.Image, x, y, w, h int) [3]uint8 {
	b := img.Bounds()
	x0, x1 := b.Min.X+x*b.Dx()/w, b.Min.X+(x+1)*b.Dx()/w
	y0, y1 := b.Min.Y+y*b.Dy()/h, b.Min.Y+(y+1)*b.Dy()/h
	if x1 <= x0 {
		x1 = x0 + 1
	}
	if y1 <= y0 {
		y1 = y0 + 1
	}

	var sr, sg, sb, n uint32
	for yy := y0; yy < y1; yy++ {
		for xx := x0; xx < x1; xx++ {
			r, g, bl, a := img.At(xx, yy).RGBA()
			n++
			if a == 0 {
				continue // nothing drawn here: black, as on the original screen
			}
			sr, sg, sb = sr+r>>8, sg+g>>8, sb+bl>>8
		}
	}
	if n == 0 {
		return [3]uint8{}
	}
	return [3]uint8{uint8(sr / n), uint8(sg / n), uint8(sb / n)}
}

// escape builds the colour sequence: 38 sets the foreground, 48 the background.
func escape(which int, c [3]uint8, trueColour bool) string {
	if trueColour {
		return fmt.Sprintf("\x1b[%d;2;%d;%d;%dm", which, c[0], c[1], c[2])
	}
	return fmt.Sprintf("\x1b[%d;5;%dm", which, xterm256(c))
}

// xterm256 maps a colour onto the 256 colour palette: the 6x6x6 cube, or the grey ramp when the
// three channels are close enough for the cube to waste them.
func xterm256(c [3]uint8) int {
	r, g, b := int(c[0]), int(c[1]), int(c[2])
	if abs(r-g) < 8 && abs(g-b) < 8 {
		switch {
		case r < 8:
			return 16
		case r > 248:
			return 231
		}
		return 232 + (r-8)*24/247
	}
	return 16 + 36*(r*5/255) + 6*(g*5/255) + (b * 5 / 255)
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
