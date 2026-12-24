// Package gui is broom's graphical front end. It reads the same packages the terminal interface
// does and shares no code with it; nothing outside cmd/ imports either one.
package gui

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"runtime"
	"sort"
	"strings"
	"unicode"

	"github.com/go-gl/gl/v3.3-core/gl"
	"github.com/go-gl/glfw/v3.3/glfw"

	"broom/internal/art"
	"broom/internal/catalog"
	"broom/internal/engine"
	"broom/internal/store"
)

func init() {
	// GLFW and OpenGL must be called from the thread that made the context.
	runtime.LockOSThread()
}

type Options struct {
	Width, Height int
	Windowed      bool
	Engine        string

	// Shot draws one frame into that file and returns. The rest of these only matter with it.
	Shot   string
	Select int
	Detail bool
	Unread bool
	Find   string

	// Demo adds that many invented games, to judge an arrangement with enough in it to judge.
	Demo int
}

func Run(catalogDir string, l store.Layout, opts Options) error {
	if opts.Width == 0 {
		opts.Width, opts.Height = 1280, 720
	}

	games, problems, err := loadGames(catalogDir, l)
	if err != nil {
		return err
	}
	games = append(games, invented(opts.Demo)...)
	if len(games) == 0 {
		return fmt.Errorf("no games in the catalogue")
	}

	win, err := openWindow(&opts)
	if err != nil {
		return err
	}
	defer glfw.Terminate()

	eng, engErr := engine.Detect(opts.Engine)
	s, err := newGrid(games, l, eng, engErr, problems)
	if err != nil {
		return err
	}
	defer s.close()

	if opts.Shot != "" {
		return shot(s, opts)
	}

	s.aside = func(running bool) {
		if running {
			win.Iconify()
			return
		}
		win.Restore()
		win.Focus()
	}
	bindKeys(win, s)
	loop(win, s)
	return nil
}

func openWindow(opts *Options) (*glfw.Window, error) {
	if err := glfw.Init(); err != nil {
		return nil, fmt.Errorf("glfw: %w", err)
	}
	glfw.WindowHint(glfw.ContextVersionMajor, 3)
	glfw.WindowHint(glfw.ContextVersionMinor, 3)
	glfw.WindowHint(glfw.OpenGLProfile, glfw.OpenGLCoreProfile)
	glfw.WindowHint(glfw.OpenGLForwardCompatible, glfw.True)

	// A frame drawn to a file has to come out the size that was asked for, so two of them can be
	// compared; full screen would give it the size of the screen instead.
	var monitor *glfw.Monitor
	if opts.Shot != "" {
		glfw.WindowHint(glfw.Visible, glfw.False)
	} else if !opts.Windowed {
		monitor = glfw.GetPrimaryMonitor()
		if mode := monitor.GetVideoMode(); mode != nil {
			opts.Width, opts.Height = mode.Width, mode.Height
			glfw.WindowHint(glfw.RedBits, mode.RedBits)
			glfw.WindowHint(glfw.GreenBits, mode.GreenBits)
			glfw.WindowHint(glfw.BlueBits, mode.BlueBits)
			glfw.WindowHint(glfw.RefreshRate, mode.RefreshRate)
		}
	}

	win, err := glfw.CreateWindow(opts.Width, opts.Height, "broom", monitor, nil)
	if err != nil {
		glfw.Terminate()
		return nil, fmt.Errorf("window: %w", err)
	}
	win.MakeContextCurrent()

	if err := gl.Init(); err != nil {
		glfw.Terminate()
		return nil, fmt.Errorf("opengl: %w", err)
	}
	gl.Enable(gl.BLEND)
	gl.BlendFunc(gl.SRC_ALPHA, gl.ONE_MINUS_SRC_ALPHA)
	gl.ClearColor(
		float32(background.R)/255, float32(background.G)/255, float32(background.B)/255, 1)
	return win, nil
}

func shot(s *grid, opts Options) error {
	if opts.Find != "" {
		s.search(true, false)
		s.find(opts.Find)
	}
	s.at = min(max(opts.Select, 0), max(len(s.view)-1, 0))
	switch {
	case opts.Detail:
		s.show(pageDetail)
	case opts.Unread:
		s.show(pageProblems)
	}
	s.frame(opts.Width, opts.Height, 0, true)
	return writePNG(opts.Shot, opts.Width, opts.Height)
}

func loop(win *glfw.Window, s *grid) {
	last := glfw.GetTime()
	for !win.ShouldClose() {
		now := glfw.GetTime()
		// Clamped: a frame can be arbitrarily long, and an animation handed half a second at once
		// arrives before it is seen.
		dt := min(now-last, 1.0/20)
		last = now

		w, h := win.GetFramebufferSize()
		s.frame(w, h, dt, false)
		win.SwapBuffers()
		glfw.PollEvents()
	}
}

func bindKeys(win *glfw.Window, s *grid) {
	// The letter that opens the search arrives twice, as a key and as the character it produces.
	// Without this the s that opens the field is also the first thing typed into it.
	swallow := false

	win.SetKeyCallback(func(_ *glfw.Window, k glfw.Key, _ int, action glfw.Action, _ glfw.ModifierKey) {
		if action != glfw.Press && action != glfw.Repeat {
			return
		}
		switch {
		case s.page == pageProblems:
			if k == glfw.KeyEscape || k == glfw.KeyP {
				s.show(pageShelf)
			}
		case s.page == pageDetail:
			detailKey(s, k)
		case s.searching:
			searchKey(s, k)
		default:
			shelfKey(win, s, k, &swallow)
		}
	})

	win.SetCharCallback(func(_ *glfw.Window, r rune) {
		if swallow {
			swallow = false
			return
		}
		if s.searching && unicode.IsPrint(r) {
			s.typed(r)
		}
	})
}

func detailKey(s *grid, k glfw.Key) {
	switch k {
	case glfw.KeyEscape:
		// While something is coming down, escape stops that rather than leaving the page.
		if !s.stop() {
			s.show(pageShelf)
		}
	case glfw.KeyEnter, glfw.KeyKPEnter:
		s.start()
	}
}

func searchKey(s *grid, k glfw.Key) {
	switch k {
	case glfw.KeyEscape:
		s.search(false, true)
	case glfw.KeyEnter, glfw.KeyKPEnter:
		s.search(false, false)
	case glfw.KeyBackspace:
		s.backspace()
	default:
		arrows(s, k)
	}
}

func shelfKey(win *glfw.Window, s *grid, k glfw.Key, swallow *bool) {
	switch k {
	case glfw.KeyEnter, glfw.KeyKPEnter:
		s.show(pageDetail)
	case glfw.KeyP:
		s.show(pageProblems)
	case glfw.KeyS:
		s.search(true, false)
		*swallow = true
	case glfw.KeyEscape:
		// The first escape puts a search away; only then does it close the window.
		if s.query != "" {
			s.search(false, true)
			return
		}
		win.SetShouldClose(true)
	case glfw.KeyQ:
		win.SetShouldClose(true)
	default:
		arrows(s, k)
	}
}

func arrows(s *grid, k glfw.Key) {
	switch k {
	case glfw.KeyRight:
		s.move(1, 0)
	case glfw.KeyLeft:
		s.move(-1, 0)
	case glfw.KeyDown:
		s.move(0, 1)
	case glfw.KeyUp:
		s.move(0, -1)
	}
}

// loadGames keeps the files it could not read: dropping them silently loses a game and says
// nothing about why it is gone.
func loadGames(dir string, l store.Layout) ([]catalog.Game, []catalog.Problem, error) {
	cached, _ := store.CachedCatalog()
	games, problems, err := catalog.LoadAll(dir, cached)
	if err != nil {
		return nil, nil, err
	}
	sort.Slice(games, func(i, j int) bool { return games[i].Name < games[j].Name })
	return games, problems, nil
}

func writePNG(path string, w, h int) error {
	pix := make([]byte, w*h*4)
	gl.ReadPixels(0, 0, int32(w), int32(h), gl.RGBA, gl.UNSIGNED_BYTE, gl.Ptr(pix))

	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		copy(img.Pix[y*img.Stride:], pix[(h-1-y)*w*4:(h-y)*w*4])
	}
	// The framebuffer's alpha ends up a little under full, and image.RGBA is premultiplied, so the
	// PNG encoder divides each colour by it and wraps the bright ones round to nothing. The screen
	// has no transparency: forcing it opaque is both true and the only way to get clean colours.
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 0xff
	}

	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

func coverOf(g catalog.Game, l store.Layout) image.Image {
	img, _, err := art.First(l.CoverCandidates(g))
	if err != nil {
		return nil
	}
	return img
}

func short(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= n {
		return s
	}
	if n < 2 {
		return ""
	}
	return s[:n-1] + "…"
}

// Everything else on screen is white at some fraction of itself over whatever the cover put there,
// which is why the interface changes colour with the game and still only names four.
var (
	background = color.RGBA{9, 6, 18, 255}
	ink        = color.RGBA{247, 245, 252, 255}
	soft       = color.RGBA{201, 195, 217, 255}
	faded      = color.RGBA{163, 156, 184, 255}
	accent     = color.RGBA{150, 110, 255, 255}
)

func invented(n int) []catalog.Game {
	names := []string{
		"Hangar Complex", "Crimson Vault", "Deep Signal", "Ashfall", "The Long Corridor",
		"Sector 19", "Nightshift", "Cobalt Reach", "Dead Air", "Lantern", "Foundry",
		"Quiet Earth", "Steel Rain", "The Undertow", "Halogen", "Verdigris",
	}
	out := make([]catalog.Game, 0, n)
	for i := range n {
		out = append(out, catalog.Game{
			ID:     fmt.Sprintf("demo%08d", i),
			Name:   names[i%len(names)],
			Author: "a catalogue that does not exist",
		})
	}
	return out
}
