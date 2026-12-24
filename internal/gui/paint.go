package gui

import (
	"image"
	"image/color"
	"math"
)

// verticalFade goes from nothing at one end to the given colour at the other; down darkens the
// bottom. A flat band reads as a panel stuck on the picture, a fade reads as part of it.
func verticalFade(to color.RGBA, height int, down bool) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 1, height))
	for y := range height {
		t := float64(y) / float64(height-1)
		if !down {
			t = 1 - t
		}
		// Cubed: a linear fade over a third of the screen is a grey screen.
		a := t * t * t
		img.Set(0, y, color.RGBA{to.R, to.G, to.B, uint8(float64(to.A) * a)})
	}
	return img
}

// rampFade is the same idea as verticalFade with a far gentler curve: it starts darkening near the
// top of the strip instead of saving it all for the bottom. It is what a name written across a
// picture sits on. The steep one is right under a whole band of writing, where most of the strip
// has to stay out of the way; it is wrong under a single line, which then sits on bare picture.
func rampFade(to color.RGBA, height int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 1, height))
	for y := range height {
		t := float64(y) / float64(height-1)
		img.Set(0, y, color.RGBA{to.R, to.G, to.B, uint8(float64(to.A) * t * t * (3 - 2*t))})
	}
	return img
}

// shelfFade is the strip the shelf disappears into at the foot of the screen. Unlike the other two
// it does not go on darkening all the way down: it reaches full darkness after knee of its height
// and holds there. That is what it is for — the covers have to be gone, not merely dim, by the
// line where they are cut off, or the cut shows.
// down true puts the clear end at the top, which is the strip the foot of the shelf fades into;
// false turns it over for the strip under the line along the top of the screen.
func shelfFade(to color.RGBA, height int, knee float64, down bool) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 1, height))
	for y := range height {
		t := float64(y) / float64(height-1)
		if !down {
			t = 1 - t
		}
		t = math.Min(t/knee, 1)
		img.Set(0, y, color.RGBA{to.R, to.G, to.B, uint8(float64(to.A) * t * t * (3 - 2*t))})
	}
	return img
}

// grain breaks up the banding a large area of slowly shaded colour falls into. Not nostalgia.
func grain(size int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	// Fixed, so two frames of the same screen differ only where the screen does.
	seed := uint32(0x9e3779b9)
	for y := range size {
		for x := range size {
			seed = seed*1664525 + 1013904223
			v := uint8(seed >> 24)
			img.Set(x, y, color.RGBA{v, v, v, 255})
		}
	}
	return img
}

// soften shrinks a picture and smooths what is left. Blurring it at full size in the shader means
// thirteen samples so far apart they read as thirteen copies rather than as one blurred picture.
func soften(img image.Image, cols int) image.Image {
	b := img.Bounds()
	rows := max(cols*b.Dy()/max(b.Dx(), 1), 1)
	small := image.NewRGBA(image.Rect(0, 0, cols, rows))

	// An area average, not a sample every so often, which on fine detail picks up the detail and
	// calls it the average. The stride still leaves some sixty readings per box, which is far past
	// where another one changes the answer, and is four hundred milliseconds against forty.
	var sum = make([][4]float64, cols*rows)
	var n = make([]float64, cols*rows)
	stepX := max(b.Dx()/(cols*8), 1)
	stepY := max(b.Dy()/(rows*8), 1)
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		ty := (y - b.Min.Y) * rows / max(b.Dy(), 1)
		for x := b.Min.X; x < b.Max.X; x += stepX {
			tx := (x - b.Min.X) * cols / max(b.Dx(), 1)
			r, g, bl, _ := img.At(x, y).RGBA()
			i := ty*cols + tx
			sum[i][0] += float64(r >> 8)
			sum[i][1] += float64(g >> 8)
			sum[i][2] += float64(bl >> 8)
			n[i]++
		}
	}
	for i := range sum {
		if n[i] == 0 {
			continue
		}
		small.Set(i%cols, i/cols, color.RGBA{
			uint8(sum[i][0] / n[i]), uint8(sum[i][1] / n[i]), uint8(sum[i][2] / n[i]), 255,
		})
	}
	return blurThrice(small)
}

// Three passes of a box is a gaussian to within what an eye can tell.
func blurThrice(src *image.RGBA) *image.RGBA {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	cur := src
	for range 3 {
		next := image.NewRGBA(src.Bounds())
		for y := range h {
			for x := range w {
				var r, g, b, n float64
				for dy := -1; dy <= 1; dy++ {
					for dx := -1; dx <= 1; dx++ {
						sx, sy := min(max(x+dx, 0), w-1), min(max(y+dy, 0), h-1)
						c := cur.RGBAAt(sx, sy)
						r, g, b, n = r+float64(c.R), g+float64(c.G), b+float64(c.B), n+1
					}
				}
				next.SetRGBA(x, y, color.RGBA{uint8(r / n), uint8(g / n), uint8(b / n), 255})
			}
		}
		cur = next
	}
	return cur
}

// backdrop is not a flat colour, which makes a large screen look like an error page.
func backdrop(top, bottom color.RGBA, height int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 1, height))
	for y := range height {
		t := float64(y) / float64(height-1)
		img.Set(0, y, color.RGBA{
			lerp(top.R, bottom.R, t), lerp(top.G, bottom.G, t), lerp(top.B, bottom.B, t), 255,
		})
	}
	return img
}

func lerp(a, b uint8, t float64) uint8 {
	return uint8(float64(a) + (float64(b)-float64(a))*t)
}

// demoCover is deliberately not a cover, so none of them can be taken for a game one could
// install.
func demoCover(i int) image.Image {
	const w, h = 320, 200
	img := image.NewRGBA(image.Rect(0, 0, w, h))

	base := math.Mod(float64(i)*57+15, 360)
	a := hsl(base, 0.45, 0.46)
	b := hsl(math.Mod(base+28, 360), 0.55, 0.17)

	angle := 0.55 + float64(i%3)*0.22
	for y := range h {
		for x := range w {
			t := float64(x)/w*0.7 + float64(y)/h*0.3
			c := color.RGBA{lerp(a.R, b.R, t), lerp(a.G, b.G, t), lerp(a.B, b.B, t), 255}

			d := float64(x)/w - float64(y)/h*angle
			if d > 0.18 && d < 0.34 {
				c = color.RGBA{
					lerp(c.R, 255, 0.10), lerp(c.G, 255, 0.10), lerp(c.B, 255, 0.10), 255,
				}
			}
			img.Set(x, y, c)
		}
	}
	return img
}

// hsl handles only the cases this needs.
func hsl(h, s, l float64) color.RGBA {
	c := (1 - math.Abs(2*l-1)) * s
	x := c * (1 - math.Abs(math.Mod(h/60, 2)-1))
	m := l - c/2

	var r, g, b float64
	switch {
	case h < 60:
		r, g, b = c, x, 0
	case h < 120:
		r, g, b = x, c, 0
	case h < 180:
		r, g, b = 0, c, x
	case h < 240:
		r, g, b = 0, x, c
	case h < 300:
		r, g, b = x, 0, c
	default:
		r, g, b = c, 0, x
	}
	return color.RGBA{
		uint8((r + m) * 255), uint8((g + m) * 255), uint8((b + m) * 255), 255,
	}
}

// vignette says where the middle of the picture is, which no amount of colour choosing does.
func vignette(size int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			dx := float64(x)/float64(size-1)*2 - 1
			dy := float64(y)/float64(size-1)*2 - 1
			d := math.Sqrt(dx*dx+dy*dy) / math.Sqrt2

			// Nothing until past halfway: starting at the centre just makes the picture muddy.
			a := math.Max(0, (d-0.55)/0.45)
			img.Set(x, y, color.RGBA{4, 2, 10, uint8(a * a * 150)})
		}
	}
	return img
}

// dominant is weighted towards the vivid pixels: averaging a mostly dark picture with one red sign
// in it gives dark grey, which is the colour that says nothing.
func dominant(img image.Image) [3]float32 {
	b := img.Bounds()
	step := max(b.Dx()/64, 1)

	var sr, sg, sb, sw float64
	for y := b.Min.Y; y < b.Max.Y; y += step {
		for x := b.Min.X; x < b.Max.X; x += step {
			r, g, bl, _ := img.At(x, y).RGBA()
			fr, fg, fb := float64(r>>8), float64(g>>8), float64(bl>>8)

			hi := math.Max(fr, math.Max(fg, fb))
			lo := math.Min(fr, math.Min(fg, fb))
			if hi == 0 {
				continue
			}
			sat := (hi - lo) / hi
			w := sat*sat*0.9 + 0.1
			sr, sg, sb, sw = sr+fr*w, sg+fg*w, sb+fb*w, sw+w
		}
	}
	if sw == 0 {
		return [3]float32{0.5, 0.45, 0.7}
	}
	r, g, bl := sr/sw, sg/sw, sb/sw

	// A light takes its colour from the picture and its strength from the design: otherwise a dark
	// cover produces none and a pale one floods the screen.
	hi := math.Max(r, math.Max(g, bl))
	if hi < 1 {
		return [3]float32{0.5, 0.45, 0.7}
	}
	k := 210 / hi
	return [3]float32{float32(r * k / 255), float32(g * k / 255), float32(bl * k / 255)}
}
