// Package art turns a game's own files into the picture that represents it in the store.
package art

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg" // registered for image.Decode: a few mods store the title screen as a JPEG
	_ "image/png"  // and most of the rest store it as a PNG
	"io"
	"os"
	"path"
	"strings"
)

// titleLump is the name of the title screen, the same in a WAD and inside a pk3.
const titleLump = "TITLEPIC"

// maxLump is a safety limit: a title screen is a few hundred kB, and a declared size beyond this
// means the file is lying rather than that the picture is big.
const maxLump = 16 << 20

// Cover returns the title picture of the game file at path.
func Cover(name string) (image.Image, error) { return cover(name, nil) }

func cover(name string, pal func() color.Palette) (image.Image, error) {
	switch ext := strings.ToLower(path.Ext(name)); ext {
	case ".wad":
		return coverFromWAD(name)
	case ".pk3", ".pk7", ".ipk3", ".ipk7", ".zip":
		return coverFromZip(name, pal)
	case ".png", ".jpg", ".jpeg":
		// A picture that is already a picture. Some games ship one; there is nothing to look for
		// inside it and nothing to decode it with but the decoders Go has.
		return coverFromImage(name)
	}
	return nil, fmt.Errorf("%s: no cover can be read from this kind of file", name)
}

// coverFromImage reads a plain picture file.
func coverFromImage(name string) (image.Image, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	img, _, err := image.Decode(io.LimitReader(f, maxCover))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return img, nil
}

// maxCover is as large as a picture standing in for a game is allowed to be. Box art is a few
// megabytes; past this something is wrong with the file rather than generous with the resolution.
const maxCover = 64 << 20

// --- WAD ---------------------------------------------------------------------------------------

// entry is one lump in a WAD directory.
type entry struct {
	name string
	pos  int64
	size int64
}

// coverFromWAD reads TITLEPIC and turns it into an image with the palette the game itself uses.
func coverFromWAD(name string) (image.Image, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	dir, err := wadDirectory(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}

	pal, err := readPlaypal(f, dir)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	raw, err := readLump(f, dir, titleLump)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	img, err := decodePicture(raw, pal)
	if err != nil {
		return nil, fmt.Errorf("%s: %s: %w", name, titleLump, err)
	}
	return img, nil
}

// wadDirectory reads the lump directory. The header is the magic ("IWAD" or "PWAD"), the number of
// lumps and the offset of the directoryitself.
func wadDirectory(r io.ReadSeeker) ([]entry, error) {
	var head struct {
		Magic [4]byte
		Count int32
		Start int32
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	if err := binary.Read(r, binary.LittleEndian, &head); err != nil {
		return nil, err
	}
	if m := string(head.Magic[:]); m != "IWAD" && m != "PWAD" {
		return nil, fmt.Errorf("not a WAD (magic %q)", m)
	}
	if head.Count < 0 || head.Count > 1<<20 || head.Start < 0 {
		return nil, fmt.Errorf("unusable directory: %d lumps at %d", head.Count, head.Start)
	}

	if _, err := r.Seek(int64(head.Start), io.SeekStart); err != nil {
		return nil, err
	}
	dir := make([]entry, 0, head.Count)
	for range head.Count {
		var e struct {
			Pos  int32
			Size int32
			Name [8]byte
		}
		if err := binary.Read(r, binary.LittleEndian, &e); err != nil {
			return nil, err
		}
		name := string(e.Name[:])
		if i := strings.IndexByte(name, 0); i >= 0 {
			name = name[:i]
		}
		dir = append(dir, entry{name: name, pos: int64(e.Pos), size: int64(e.Size)})
	}
	return dir, nil
}

// readLump returns the contents of the named lump. The last one with that name wins: in a WAD a
// later lump replaces an earlier one of the same name, which is how patches work.
func readLump(r io.ReadSeeker, dir []entry, name string) ([]byte, error) {
	var found *entry
	for i := range dir {
		if strings.EqualFold(dir[i].name, name) {
			found = &dir[i]
		}
	}
	if found == nil {
		return nil, fmt.Errorf("lump %s is missing", name)
	}
	if found.size < 0 || found.size > maxLump {
		return nil, fmt.Errorf("lump %s declares %d bytes", name, found.size)
	}
	if _, err := r.Seek(found.pos, io.SeekStart); err != nil {
		return nil, err
	}
	buf := make([]byte, found.size)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, fmt.Errorf("lump %s: %w", name, err)
	}
	return buf, nil
}

// readPlaypal reads the game's palette. PLAYPAL holds several palettes — the ones used for the
// damage and item-pickup flashes — and the first is the normal one.
func readPlaypal(r io.ReadSeeker, dir []entry) (color.Palette, error) {
	raw, err := readLump(r, dir, "PLAYPAL")
	if err != nil {
		return nil, err
	}
	return decodePlaypal(raw)
}

// decodePlaypal turns the first 256 RGB triplets into a palette.
func decodePlaypal(raw []byte) (color.Palette, error) {
	const size = 256 * 3
	if len(raw) < size {
		return nil, fmt.Errorf("PLAYPAL: %d bytes, at least %d are needed", len(raw), size)
	}
	pal := make(color.Palette, 256)
	for i := range 256 {
		pal[i] = color.RGBA{R: raw[i*3], G: raw[i*3+1], B: raw[i*3+2], A: 0xff}
	}
	return pal, nil
}

// decodePicture decodes Doom's picture format: a header with the size, one offset per column, and
// then each column as a series of vertical runs ("posts"). It is a format made for transparency —
// anything no post covers is simply not drawn — which is why the pixels are written into an image
// that starts out completely transparent.
func decodePicture(raw []byte, pal color.Palette) (image.Image, error) {
	if len(raw) < 8 {
		return nil, fmt.Errorf("only %d bytes, not even the header", len(raw))
	}
	width := int(int16(binary.LittleEndian.Uint16(raw[0:])))
	height := int(int16(binary.LittleEndian.Uint16(raw[2:])))
	if width <= 0 || height <= 0 || width > 4096 || height > 4096 {
		return nil, fmt.Errorf("unusable size %dx%d", width, height)
	}
	if len(raw) < 8+4*width {
		return nil, fmt.Errorf("the column table does not fit in %d bytes", len(raw))
	}

	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for x := range width {
		off := int(binary.LittleEndian.Uint32(raw[8+4*x:]))
		for {
			if off < 0 || off >= len(raw) {
				return nil, fmt.Errorf("column %d points outside the lump", x)
			}
			top := raw[off]
			if top == 0xff { // the column ends here
				break
			}
			if off+2 >= len(raw) {
				return nil, fmt.Errorf("column %d: truncated post", x)
			}
			n := int(raw[off+1])
			start := off + 3 // one padding byte after the length
			if start+n > len(raw) {
				return nil, fmt.Errorf("column %d: a post of %d bytes does not fit", x, n)
			}
			for i := range n {
				y := int(top) + i
				if y < 0 || y >= height {
					continue
				}
				img.Set(x, y, pal[raw[start+i]])
			}
			off = start + n + 1 // and one padding byte before the next post
		}
	}
	return img, nil
}

// --- pk3 / zip ---------------------------------------------------------------------------------

// coverFromZip looks for the title screen inside a pk3. The mods keep it as an ordinary PNG,
// usually under graphics/, so the standard library is enough to read it.
func coverFromZip(name string, pal func() color.Palette) (image.Image, error) {
	r, err := zip.OpenReader(name)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	defer r.Close()

	found := titleEntries(r.File)
	if len(found) == 0 {
		return nil, fmt.Errorf("%s: no %s inside", name, titleLump)
	}

	// A mod that ships its own palette means it for its own pictures, so that one comes first and
	// the game's is only asked for if there is none.
	palette := func() color.Palette {
		if p := zipPalette(r.File); p != nil {
			return p
		}
		if pal != nil {
			return pal()
		}
		return nil
	}

	var last error
	for _, zf := range found {
		img, err := decodeEntry(zf, palette)
		if err == nil {
			return img, nil
		}
		last = err
	}
	return nil, fmt.Errorf("%s: %w", name, last)
}

// decodeEntry reads one title screen, whatever it turns out to be made of. The name says nothing
// about the format — the engine itself goes by the contents, and mods duly ship a PNG under a name
// with no extension at all — so the bytes are tried as a picture Go knows first, and as a Doom
// lump after that.
func decodeEntry(zf *zip.File, palette func() color.Palette) (image.Image, error) {
	f, err := zf.Open()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", zf.Name, err)
	}
	defer f.Close()

	raw, err := io.ReadAll(io.LimitReader(f, maxLump))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", zf.Name, err)
	}
	if img, _, err := image.Decode(bytes.NewReader(raw)); err == nil {
		return img, nil
	}

	pal := palette()
	if pal == nil {
		return nil, fmt.Errorf("%s: not a picture, and there is no palette to read it as a Doom lump with", zf.Name)
	}
	img, err := decodePicture(raw, pal)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", zf.Name, err)
	}
	return img, nil
}

// titleEntries are the entries that could be the title screen, in the order the archive lists
// them. The extension is ignored rather than required: ZDoom identifies a lump by its contents,
// and the mods take it at its word — My House keeps its title screen in "GRAPHICS/TITLEPIC", a PNG
// with no extension, which a rule that asked for "titlepic.png" walked straight past.
func titleEntries(files []*zip.File) []*zip.File {
	var out []*zip.File
	for _, zf := range files {
		base := path.Base(zf.Name)
		if strings.EqualFold(strings.TrimSuffix(base, path.Ext(base)), titleLump) {
			out = append(out, zf)
		}
	}
	return out
}

// zipPalette reads a PLAYPAL out of the archive, when the mod carries one of its own.
func zipPalette(files []*zip.File) color.Palette {
	for _, zf := range files {
		base := path.Base(zf.Name)
		if !strings.EqualFold(strings.TrimSuffix(base, path.Ext(base)), "PLAYPAL") {
			continue
		}
		f, err := zf.Open()
		if err != nil {
			continue
		}
		raw, err := io.ReadAll(io.LimitReader(f, maxLump))
		f.Close()
		if err != nil {
			continue
		}
		if pal, err := decodePlaypal(raw); err == nil {
			return pal
		}
	}
	return nil
}

// paletteFrom finds a palette among the candidates: the first WAD that has one. The IWAD is the
// last of them and is where it comes from in practice, which is the right answer — a pk3 that
// draws with Doom's colours is drawing with the colours of the game it is played with.
func paletteFrom(paths []string) color.Palette {
	for _, p := range paths {
		if strings.ToLower(path.Ext(p)) != ".wad" {
			continue
		}
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		dir, err := wadDirectory(f)
		if err != nil {
			f.Close()
			continue
		}
		pal, err := readPlaypal(f, dir)
		f.Close()
		if err == nil {
			return pal
		}
	}
	return nil
}

// First returns the cover of the first file that has one, along with the path it came from. The
// caller passes the candidates in order of preference: a game's own files come before the IWAD it
// plays with, because a mod that replaces the title screen is showing its own, not Doom's.
func First(paths []string) (image.Image, string, error) {
	// Looked for once, and only if something asks: reading a palette means opening the IWAD, and
	// the common case is a title screen that carries its own colours and never needs one.
	var pal color.Palette
	asked := false
	palette := func() color.Palette {
		if !asked {
			pal, asked = paletteFrom(paths), true
		}
		return pal
	}

	var last error
	for _, p := range paths {
		img, err := cover(p, palette)
		if err == nil {
			return img, p, nil
		}
		last = err
	}
	if last == nil {
		last = fmt.Errorf("no file to read a cover from")
	}
	return nil, "", last
}
