package gui

import (
	_ "embed"
	"image"
	"image/color"
	"image/draw"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// Inter, under the SIL Open Font Licence; the licence travels with the files in fonts/.
var (
	//go:embed fonts/InterDisplay-Black.ttf
	displayBlack []byte
	//go:embed fonts/Inter-SemiBold.ttf
	interSemiBold []byte
	//go:embed fonts/Inter-Regular.ttf
	interRegular []byte
)

// display is for the one large title on screen, semibold for labels, regular for prose.
type weight int

const (
	regular weight = iota
	semibold
	display
)

// OpenGL has no notion of a letter: text is rasterised on the CPU and uploaded as a texture like
// any other, which is why every string is cached.
type typeface struct {
	faces map[float64]font.Face
	src   *opentype.Font
}

func newTypeface(ttf []byte) (*typeface, error) {
	f, err := opentype.Parse(ttf)
	if err != nil {
		return nil, err
	}
	return &typeface{faces: map[float64]font.Face{}, src: f}, nil
}

func (t *typeface) at(size float64) font.Face {
	if f, ok := t.faces[size]; ok {
		return f
	}
	f, err := opentype.NewFace(t.src, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		panic("the built-in font cannot be sized: " + err.Error())
	}
	t.faces[size] = f
	return f
}

type fonts struct{ byWeight [3]*typeface }

func newFonts() (*fonts, error) {
	var f fonts
	for i, ttf := range [][]byte{interRegular, interSemiBold, displayBlack} {
		t, err := newTypeface(ttf)
		if err != nil {
			return nil, err
		}
		f.byWeight[i] = t
	}
	return &f, nil
}

func (f *fonts) face(w weight, size float64) font.Face { return f.byWeight[w].at(size) }

// label is a piece of text already on the graphics card, with the size it came out.
type label struct {
	tex  texture
	w, h int
	base int // two labels of different sizes line up on this, not on their tops
}

// The key carries everything that changes the picture, so a changed colour, size or spacing makes
// a new texture rather than quietly reusing the old.
type labels struct {
	fonts *fonts
	made  map[string]label
}

func newLabels(f *fonts) *labels { return &labels{fonts: f, made: map[string]label{}} }

// track is extra space between letters, in pixels: a word set large wants its letters closed up,
// a small one in capitals opened out.
func (l *labels) get(text string, w weight, size float64, c color.RGBA, track float64) label {
	if text == "" {
		text = " "
	}
	key := string([]byte{byte(w), byte(int(size)), byte(int(track * 4)), c.R, c.G, c.B, c.A}) + text
	if lab, ok := l.made[key]; ok {
		return lab
	}

	img, base := rasterise(l.fonts.face(w, size), size, text, c, track)

	b := img.Bounds()
	lab := label{tex: upload(img), w: b.Dx(), h: b.Dy(), base: base}
	l.made[key] = lab
	return lab
}

// solid is a colour as a very small picture: drawing a rectangle and drawing a picture are the
// same operation here.
func solid(c color.RGBA) texture {
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	draw.Draw(img, img.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
	return upload(img)
}

// rasterise is separate from the caching and the upload so what comes out of the font can be
// looked at on its own: the only way to tell a fault in the lettering from one in the drawing.
func rasterise(face font.Face, size float64, text string, c color.RGBA, track float64) (*image.RGBA, int) {
	m := face.Metrics()

	// The picture has to be exactly as big as the words: slack in it would be stretched by the
	// quad. Spacing is added per letter here and below, so the two cannot drift apart.
	runes := []rune(text)
	adv := 0.0
	for i, r := range runes {
		a, ok := face.GlyphAdvance(r)
		if !ok {
			a, _ = face.GlyphAdvance(' ')
		}
		adv += float64(a) / 64
		if i < len(runes)-1 {
			adv += track
		}
	}

	pad := int(size/4) + 2 // the overhang of a heavy weight, and rounding
	img := image.NewRGBA(image.Rect(0, 0, int(adv)+pad*2, (m.Ascent+m.Descent).Ceil()+pad*2))
	base := m.Ascent.Ceil() + pad

	d := &font.Drawer{
		Dst:  img,
		Src:  image.NewUniform(c),
		Face: face,
		Dot:  fixed.Point26_6{X: fixed.I(pad), Y: fixed.I(base)},
	}
	for _, r := range runes {
		d.DrawString(string(r))
		d.Dot.X += fixed.Int26_6(track * 64)
	}
	return img, base
}
