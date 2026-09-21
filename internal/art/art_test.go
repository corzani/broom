package art

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// picture encodes a solid rectangle in Doom's picture format: one post per column, covering the
// whole height. It is the shape TITLEPIC has in a real game, where nothing is transparent.
func picture(w, h int, idx byte) []byte {
	var body bytes.Buffer
	offsets := make([]uint32, w)
	header := 8 + 4*w
	for x := range w {
		offsets[x] = uint32(header + body.Len())
		body.WriteByte(0)       // topdelta: the post starts at the top
		body.WriteByte(byte(h)) // length
		body.WriteByte(0)       // padding
		body.Write(bytes.Repeat([]byte{idx}, h))
		body.WriteByte(0)    // padding
		body.WriteByte(0xff) // the column ends here
	}

	var out bytes.Buffer
	binary.Write(&out, binary.LittleEndian, int16(w))
	binary.Write(&out, binary.LittleEndian, int16(h))
	binary.Write(&out, binary.LittleEndian, int16(0))
	binary.Write(&out, binary.LittleEndian, int16(0))
	binary.Write(&out, binary.LittleEndian, offsets)
	out.Write(body.Bytes())
	return out.Bytes()
}

// playpal builds a palette where index 1 is red and index 2 is green, enough to tell the colours
// apart in the assertions.
func playpal() []byte {
	pal := make([]byte, 256*3)
	pal[1*3], pal[1*3+1], pal[1*3+2] = 0xff, 0x00, 0x00
	pal[2*3], pal[2*3+1], pal[2*3+2] = 0x00, 0xff, 0x00
	return pal
}

// buildWAD writes a WAD holding the given lumps, in order: the data first, the directory last.
func buildWAD(t *testing.T, dir, name string, lumps [][2]any) string {
	t.Helper()

	var data bytes.Buffer
	type ent struct {
		pos, size int32
		name      string
	}
	var entries []ent
	for _, l := range lumps {
		n, b := l[0].(string), l[1].([]byte)
		entries = append(entries, ent{pos: int32(12 + data.Len()), size: int32(len(b)), name: n})
		data.Write(b)
	}

	var out bytes.Buffer
	out.WriteString("IWAD")
	binary.Write(&out, binary.LittleEndian, int32(len(entries)))
	binary.Write(&out, binary.LittleEndian, int32(12+data.Len()))
	out.Write(data.Bytes())
	for _, e := range entries {
		binary.Write(&out, binary.LittleEndian, e.pos)
		binary.Write(&out, binary.LittleEndian, e.size)
		var n [8]byte
		copy(n[:], e.name)
		out.Write(n[:])
	}

	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCoverFromWAD(t *testing.T) {
	p := buildWAD(t, t.TempDir(), "test.wad", [][2]any{
		{"PLAYPAL", playpal()},
		{"TITLEPIC", picture(8, 4, 1)},
	})

	img, err := Cover(p)
	if err != nil {
		t.Fatal(err)
	}
	if got := img.Bounds(); got.Dx() != 8 || got.Dy() != 4 {
		t.Fatalf("size = %v", got)
	}
	r, g, b, a := img.At(3, 2).RGBA()
	if r>>8 != 0xff || g != 0 || b != 0 || a == 0 {
		t.Errorf("the palette was not applied: %d %d %d %d", r>>8, g, b, a)
	}
}

// The last lump with a given name wins: in a WAD a later one replaces an earlier one, which is
// how patches work.
func TestLaterLumpWins(t *testing.T) {
	p := buildWAD(t, t.TempDir(), "test.wad", [][2]any{
		{"PLAYPAL", playpal()},
		{"TITLEPIC", picture(8, 4, 1)}, // red
		{"TITLEPIC", picture(8, 4, 2)}, // green, and this is the one that counts
	})

	img, err := Cover(p)
	if err != nil {
		t.Fatal(err)
	}
	if r, g, _, _ := img.At(0, 0).RGBA(); g>>8 != 0xff || r != 0 {
		t.Errorf("the replacing lump was not used: r=%d g=%d", r>>8, g>>8)
	}
}

func TestCoverFromZip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "mod.pk3")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	// A directory and mixed case, the way the real mods write it.
	e, err := w.Create("Graphics/TITLEPIC.png")
	if err != nil {
		t.Fatal(err)
	}
	src := image.NewRGBA(image.Rect(0, 0, 6, 3))
	src.Set(1, 1, color.RGBA{R: 0x10, G: 0x20, B: 0x30, A: 0xff})
	if err := png.Encode(e, src); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()

	img, err := Cover(p)
	if err != nil {
		t.Fatal(err)
	}
	if got := img.Bounds(); got.Dx() != 6 || got.Dy() != 3 {
		t.Fatalf("size = %v", got)
	}
	if r, g, b, _ := img.At(1, 1).RGBA(); r>>8 != 0x10 || g>>8 != 0x20 || b>>8 != 0x30 {
		t.Errorf("colour = %d %d %d", r>>8, g>>8, b>>8)
	}
}

func TestCoverRefusesWhatItCannotRead(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Cover(p); err == nil {
		t.Error("a .txt has no cover to read")
	}
	if _, err := Cover(filepath.Join(dir, "missing.wad")); err == nil {
		t.Error("a file that does not exist should give an error")
	}
}

// A malformed picture must give an error, never a panic: these bytes come from files broom did
// not write.
func TestDecodePictureRejectsGarbage(t *testing.T) {
	pal, err := decodePlaypal(playpal())
	if err != nil {
		t.Fatal(err)
	}
	good := picture(4, 4, 1)

	cases := map[string][]byte{
		"empty":                   {},
		"header only":             good[:8],
		"truncated column table":  good[:10],
		"absurd size":             {0xff, 0x7f, 0xff, 0x7f, 0, 0, 0, 0},
		"column pointing outside": append(append([]byte{}, good[:8]...), bytes.Repeat([]byte{0xff}, len(good)-8)...),
		"cut in the middle":       good[:len(good)-3],
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := decodePicture(raw, pal); err == nil {
				t.Error("this should have been refused")
			}
		})
	}
}

func TestANSIShape(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 320, 200))

	for _, tc := range []struct {
		name   string
		blocks Blocks
		fill   rune
	}{
		// An empty picture is one flat colour, so each cell comes out as the character that uses
		// the background alone: the half block still draws itself, a sextant is a blank.
		{"half", Half, '▀'},
		{"sextant", Sextant, ' '},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := Options{TrueColour: true, Blocks: tc.blocks}
			out := ANSI(img, 80, o)

			lines := strings.Split(out, "\n")
			// 320x200 was shown on a 4:3 screen, so it is drawn at 4:3: 80 columns of cells two
			// units tall make 30 lines, not the 25 the square-pixel arithmetic would give. The
			// characters used inside a cell do not change that.
			if len(lines) != 30 {
				t.Errorf("lines = %d, want 30", len(lines))
			}
			if !strings.Contains(out, "\x1b[0m") {
				t.Error("every line has to reset the colour, or it bleeds into the rest of the screen")
			}
			if n := strings.Count(lines[0], string(tc.fill)); n != 80 {
				t.Errorf("cells on the first line = %d, want 80", n)
			}
			if ANSI(nil, 80, o) != "" || ANSI(img, 0, o) != "" {
				t.Error("with nothing to draw it has to give back nothing, not panic")
			}
		})
	}
}

// TestSextantCodepoints checks the mapping against the block it stands on: 64 shapes, all
// different, and the 60 that Unicode did not already have laid out in order from U+1FB00.
func TestSextantCodepoints(t *testing.T) {
	older := map[int]rune{0: ' ', 0b010101: '▌', 0b101010: '▐', 0b111111: '█'}

	seen := make(map[rune]int, 64)
	for bits := range 64 {
		r := sextant(bits)
		if prev, dup := seen[r]; dup {
			t.Fatalf("%06b and %06b both draw %q", prev, bits, r)
		}
		seen[r] = bits

		if want, ok := older[bits]; ok {
			if r != want {
				t.Errorf("%06b = %q, want the character Unicode already had, %q", bits, r, want)
			}
			continue
		}
		if r < 0x1FB00 || r > 0x1FB3B {
			t.Errorf("%06b = %U, outside the sextant block", bits, r)
		}
	}

	// The ends of the block, and one in between: the bits count up in reading order, with the top
	// left corner in the lowest one.
	for _, tc := range []struct {
		bits int
		want rune
	}{
		{0b000001, 0x1FB00}, // top left alone
		{0b000011, 0x1FB02}, // the whole top edge
		{0b111110, 0x1FB3B}, // everything but the top left corner
	} {
		if got := sextant(tc.bits); got != tc.want {
			t.Errorf("sextant(%06b) = %U, want %U", tc.bits, got, tc.want)
		}
	}
}

// TestSextantSplit draws an edge one cell wide and checks it comes out whole: the two colours kept
// as they were and the character standing exactly where the edge is. This is what a half block
// cannot do, because it can only cut a cell across.
func TestSextantSplit(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 3))
	for y := range 3 {
		img.Set(0, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		img.Set(1, y, color.RGBA{A: 255})
	}

	out := ANSI(img, 1, Options{TrueColour: true, Blocks: Sextant})
	if !strings.Contains(out, "▌") {
		t.Errorf("a vertical edge has to be drawn as a left half block, got %q", out)
	}
	if !strings.Contains(out, "\x1b[38;2;255;255;255m") {
		t.Errorf("the light side has to keep its colour, got %q", out)
	}
	if !strings.Contains(out, "\x1b[48;2;0;0;0m") {
		t.Errorf("the dark side has to keep its colour, got %q", out)
	}

	// The same picture with half blocks can only average the two together, which is the loss the
	// sextants are there to avoid.
	if half := ANSI(img, 1, Options{TrueColour: true, Blocks: Half}); !strings.Contains(half, "127") {
		t.Errorf("with half blocks the edge has to come out as the average, got %q", half)
	}
}

// The proof on the real thing: the games the user has installed. Skipped when they are not there,
// so the suite stays green on a machine with an empty data directory.
func TestRealGameFiles(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	shared := filepath.Join(home, ".local", "share", "broom", "shared")

	for _, name := range []string{"freedoom1.wad", "freedoom2.wad"} {
		p := filepath.Join(shared, name)
		if _, err := os.Stat(p); err != nil {
			t.Skipf("%s is not installed", name)
		}
		img, err := Cover(p)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		b := img.Bounds()
		if b.Dx() != 320 || b.Dy() != 200 {
			t.Errorf("%s: title screen %dx%d, expected 320x200", name, b.Dx(), b.Dy())
		}
		fmt.Printf("\n%s — %dx%d\n%s\n", name, b.Dx(), b.Dy(), ANSI(img, 80, Options{TrueColour: true}))
	}
}
