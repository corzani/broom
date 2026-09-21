// Package art turns a game's own files into the picture that represents it in the store.
//
// Doom-engine games carry their own cover: TITLEPIC, the screen shown when the game starts. There
// is nothing to download, no field to invent in the YAML and nothing to redistribute — the image
// is already inside the file the user installed. Two formats cover everything in practice: the
// picture format of the original WADs, and plain PNG in the pk3 of the modern mods.
package art

import (
	"archive/zip"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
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

// Cover returns the title picture of the game file at path. A `.wad` is read in Doom's own picture
// format with its PLAYPAL palette; a `.pk3`, `.pk7` or `.zip` is searched for a title PNG.
func Cover(name string) (image.Image, error) {
	switch ext := strings.ToLower(path.Ext(name)); ext {
	case ".wad":
		return coverFromWAD(name)
	case ".pk3", ".pk7", ".zip":
		return coverFromZip(name)
	}
	return nil, fmt.Errorf("%s: no cover can be read from this kind of file", name)
}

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
func coverFromZip(name string) (image.Image, error) {
	r, err := zip.OpenReader(name)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	defer r.Close()

	zf := findTitle(r.File)
	if zf == nil {
		return nil, fmt.Errorf("%s: no %s.png inside", name, strings.ToLower(titleLump))
	}
	f, err := zf.Open()
	if err != nil {
		return nil, fmt.Errorf("%s: %s: %w", name, zf.Name, err)
	}
	defer f.Close()

	img, err := png.Decode(io.LimitReader(f, maxLump))
	if err != nil {
		return nil, fmt.Errorf("%s: %s: %w", name, zf.Name, err)
	}
	return img, nil
}

// findTitle picks the title PNG whatever directory it sits in and however it is cased: the mods
// are inconsistent about both, "Graphics/TITLEPIC.png" and "graphics/titlepic.png" alike.
func findTitle(files []*zip.File) *zip.File {
	want := strings.ToLower(titleLump) + ".png"
	for _, zf := range files {
		if strings.ToLower(path.Base(zf.Name)) == want {
			return zf
		}
	}
	return nil
}

// First returns the cover of the first file that has one, along with the path it came from. The
// caller passes the candidates in order of preference: a game's own files come before the IWAD it
// plays with, because a mod that replaces the title screen is showing its own, not Doom's.
func First(paths []string) (image.Image, string, error) {
	var last error
	for _, p := range paths {
		img, err := Cover(p)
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
