package gui

import (
	"fmt"
	"image"
	"image/draw"
	"strings"

	"github.com/go-gl/gl/v3.3-core/gl"
)

// Everything drawn is this one unit square, moved and scaled by a rectangle given in pixels.
const vertexShader = `
#version 330 core
layout (location = 0) in vec2 corner;

uniform vec2 screen;   // window size in pixels
uniform vec4 rect;     // x, y, width, height in pixels, y from the top
uniform vec4 uvrect;   // which part of the picture to show: x, y, width, height, 0..1
out vec2 uv;           // where to read the picture
out vec2 local;        // where we are in the card itself, 0..1, whatever the picture does

void main() {
    // No flip: the texture is uploaded first row first and the quad is placed with y growing
    // downwards, so they already meet. Flipping here too puts the whole screen upside down.
    uv = uvrect.xy + corner * uvrect.zw;
    local = corner;
    vec2 px = rect.xy + corner * rect.zw;
    vec2 ndc = vec2(px.x / screen.x * 2.0 - 1.0, 1.0 - px.y / screen.y * 2.0);
    gl_Position = vec4(ndc, 0.0, 1.0);
}
` + "\x00"

// One pass rather than a proper two-pass gaussian: at the size these are drawn the difference is
// not visible, and it keeps a card to a single draw call.
const fragmentShader = `
#version 330 core
in vec2 uv;
in vec2 local;
out vec4 colour;

uniform sampler2D tex;
uniform vec2 texel;      // 1 / texture size, for stepping between samples
uniform float blur;      // 0 = sharp, 1 = the full radius
uniform float dim;       // 0 = as it is, 1 = black
uniform vec2 size;       // the card in pixels, for the corners and the border
uniform float radius;    // corner radius in pixels
uniform vec4 border;     // rgb and width in pixels; width 0 draws none
uniform float edge;      // how much of the border colour to lay on, 0 to 1
uniform float glow;      // pixels over which the edge fades out; 0 is a hard edge
uniform float alpha;     // how solid the whole card is, for fading one in or out
uniform vec3 tint;       // multiplied into the picture; white leaves it alone
uniform float grey;      // 0 leaves the colour alone, 1 takes all of it out
uniform float crisp;     // 1 magnifies the picture with hard texel edges instead of a smear

// A title screen is 320 by 200 drawn eight hundred across, and linear filtering turns a drawing
// into a blur of one. This reads at the middle of each source pixel and crosses between two of
// them over one screen pixel: nearest gives a staircase, linear gives a smear, this gives neither.
vec2 pick(vec2 p) {
    if (crisp < 0.5) return p;
    vec2 t = p / texel;
    vec2 d = fwidth(t);
    // Magnifying only. Shrinking walks over more than a texel per pixel, where snapping to texel
    // centres is nearest-neighbour sampling and a photograph comes out crawling with stairs.
    if (max(d.x, d.y) > 1.0) return p;
    vec2 i = floor(t) + 0.5;
    return (i + clamp((t - i) / max(d, vec2(1e-4)), -0.5, 0.5)) * texel;
}

vec4 sample_blurred() {
    if (blur <= 0.001) return texture(tex, pick(uv));

    // A gaussian with sigma 2, normalised.
    const float w[7] = float[](0.1974, 0.1747, 0.1210, 0.0656, 0.0278, 0.0092, 0.0024);
    vec4 sum = texture(tex, uv) * w[0];
    for (int i = 1; i < 7; i++) {
        vec2 d = texel * float(i) * blur * 6.0;
        sum += texture(tex, uv + vec2(d.x, 0.0)) * w[i] * 0.5;
        sum += texture(tex, uv - vec2(d.x, 0.0)) * w[i] * 0.5;
        sum += texture(tex, uv + vec2(0.0, d.y)) * w[i] * 0.5;
        sum += texture(tex, uv - vec2(0.0, d.y)) * w[i] * 0.5;
    }
    return sum;
}

// roundedDistance is how far outside the rounded rectangle a point is; negative inside.
float roundedDistance(vec2 p) {
    vec2 half_size = size * 0.5;
    vec2 q = abs(p - half_size) - (half_size - vec2(radius));
    return length(max(q, 0.0)) + min(max(q.x, q.y), 0.0) - radius;
}

void main() {
    vec4 c = sample_blurred();
    c.rgb *= tint * (1.0 - dim);
    // Two covers side by side, one grey and one not, say which is chosen even at the edge of the
    // eye, where a difference in brightness alone reads as nothing but that.
    if (grey > 0.001) {
        c.rgb = mix(c.rgb, vec3(dot(c.rgb, vec3(0.299, 0.587, 0.114))), grey);
    }

    // The shape is measured in the card, not in the picture. Using uv here was wrong the moment
    // the picture started being cropped to fill the card: the corners and the border went with it.
    vec2 p = local * size;
    float d = roundedDistance(p);

    // One pixel of smoothing is an edge; a great deal of it is a haze, which is what the shadow
    // under a tile and the halo around the chosen one are made of.
    float inside = 1.0 - smoothstep(-max(glow, 1.0), 0.0, d);
    if (border.a > 0.0) {
        float rim = smoothstep(-border.a - 1.0, -border.a, d);
        c.rgb = mix(c.rgb, border.rgb, rim * edge);
    }
    colour = vec4(c.rgb, c.a * inside * alpha);
}
` + "\x00"

// Uniform locations are looked up once: by name costs a string comparison in the driver.
type program struct {
	id                             uint32
	vao                            uint32
	screen, rect, texel            int32
	blur, dim, size, radius, borde int32
	uvrect, glow, alpha, tint      int32
	edge, grey, crisp              int32
}

func newProgram() (*program, error) {
	vs, err := compile(vertexShader, gl.VERTEX_SHADER)
	if err != nil {
		return nil, fmt.Errorf("vertex shader: %w", err)
	}
	fs, err := compile(fragmentShader, gl.FRAGMENT_SHADER)
	if err != nil {
		return nil, fmt.Errorf("fragment shader: %w", err)
	}

	id := gl.CreateProgram()
	gl.AttachShader(id, vs)
	gl.AttachShader(id, fs)
	gl.LinkProgram(id)
	var ok int32
	if gl.GetProgramiv(id, gl.LINK_STATUS, &ok); ok == gl.FALSE {
		return nil, fmt.Errorf("linking: %s", programLog(id))
	}
	gl.DeleteShader(vs)
	gl.DeleteShader(fs)

	corners := []float32{0, 0, 1, 0, 0, 1, 1, 1}
	var vao, vbo uint32
	gl.GenVertexArrays(1, &vao)
	gl.BindVertexArray(vao)
	gl.GenBuffers(1, &vbo)
	gl.BindBuffer(gl.ARRAY_BUFFER, vbo)
	gl.BufferData(gl.ARRAY_BUFFER, len(corners)*4, gl.Ptr(corners), gl.STATIC_DRAW)
	gl.EnableVertexAttribArray(0)
	gl.VertexAttribPointerWithOffset(0, 2, gl.FLOAT, false, 2*4, 0)

	p := &program{id: id, vao: vao}
	for _, u := range []struct {
		name string
		at   *int32
	}{
		{"screen", &p.screen}, {"rect", &p.rect}, {"texel", &p.texel},
		{"blur", &p.blur}, {"dim", &p.dim}, {"size", &p.size},
		{"radius", &p.radius}, {"border", &p.borde}, {"uvrect", &p.uvrect},
		{"glow", &p.glow}, {"alpha", &p.alpha}, {"tint", &p.tint}, {"edge", &p.edge}, {"grey", &p.grey}, {"crisp", &p.crisp},
	} {
		*u.at = gl.GetUniformLocation(id, gl.Str(u.name+"\x00"))
	}
	return p, nil
}

func compile(src string, kind uint32) (uint32, error) {
	s := gl.CreateShader(kind)
	csrc, free := gl.Strs(src)
	gl.ShaderSource(s, 1, csrc, nil)
	free()
	gl.CompileShader(s)

	var ok int32
	if gl.GetShaderiv(s, gl.COMPILE_STATUS, &ok); ok == gl.FALSE {
		var n int32
		gl.GetShaderiv(s, gl.INFO_LOG_LENGTH, &n)
		log := strings.Repeat("\x00", int(n+1))
		gl.GetShaderInfoLog(s, n, nil, gl.Str(log))
		return 0, fmt.Errorf("%s", strings.TrimRight(log, "\x00\n"))
	}
	return s, nil
}

func programLog(id uint32) string {
	var n int32
	gl.GetProgramiv(id, gl.INFO_LOG_LENGTH, &n)
	log := strings.Repeat("\x00", int(n+1))
	gl.GetProgramInfoLog(id, n, nil, gl.Str(log))
	return strings.TrimRight(log, "\x00\n")
}

// card is one rectangle to draw. Everything on screen is one of these: the covers, the panels
// behind the text, and the text itself, which is a picture by the time it gets here.
type card struct {
	tex        texture
	x, y, w, h float32
	blur, dim  float32
	radius     float32
	border     [4]float32 // r, g, b, width in pixels
	edge       float32    // how strongly the border is laid on; zero is read as all of it
	grey       float32    // here zero does mean zero
	crisp      bool       // for the covers only: on text it would undo the smoothing they were drawn with
	uv         [4]float32 // the part of the picture to show; zero means all of it
	glow       float32    // spreads the edge over that many pixels: a shadow, or the light around a tile
	fade       float32    // zero is read as fully solid: invisible is never what a caller meant
	colour     [3]float32 // multiplied in; zero means leave it alone, which is how one white texture
	// serves as every flat colour on screen
	repeat bool
}

func (p *program) draw(c card, screenW, screenH int) {
	gl.UseProgram(p.id)
	gl.BindVertexArray(p.vao)
	gl.BindTexture(gl.TEXTURE_2D, c.tex.id)

	gl.Uniform2f(p.screen, float32(screenW), float32(screenH))
	gl.Uniform4f(p.rect, c.x, c.y, c.w, c.h)
	gl.Uniform2f(p.texel, 1/float32(max(c.tex.w, 1)), 1/float32(max(c.tex.h, 1)))
	gl.Uniform1f(p.blur, c.blur)
	gl.Uniform1f(p.dim, c.dim)
	gl.Uniform2f(p.size, c.w, c.h)
	gl.Uniform1f(p.radius, c.radius)
	gl.Uniform4f(p.borde, c.border[0], c.border[1], c.border[2], c.border[3])
	if c.edge == 0 {
		c.edge = 1
	}
	gl.Uniform1f(p.edge, c.edge)
	gl.Uniform1f(p.grey, c.grey)
	crisp := float32(0)
	if c.crisp {
		crisp = 1
	}
	gl.Uniform1f(p.crisp, crisp)
	if c.uv[2] == 0 {
		c.uv = [4]float32{0, 0, 1, 1}
	}
	gl.Uniform4f(p.uvrect, c.uv[0], c.uv[1], c.uv[2], c.uv[3])
	gl.Uniform1f(p.glow, c.glow)
	if c.fade == 0 {
		c.fade = 1
	}
	gl.Uniform1f(p.alpha, c.fade)
	if c.colour == [3]float32{} {
		c.colour = [3]float32{1, 1, 1}
	}
	gl.Uniform3f(p.tint, c.colour[0], c.colour[1], c.colour[2])

	gl.DrawArrays(gl.TRIANGLE_STRIP, 0, 4)
}

// The size is kept because the shader needs it to know how far one texel is.
type texture struct {
	id   uint32
	w, h int
}

// upload clamps at the edges: a blur that wrapped would pull the opposite side of the picture
// into the border.
func upload(img image.Image) texture {
	b := img.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)

	var id uint32
	gl.GenTextures(1, &id)
	gl.BindTexture(gl.TEXTURE_2D, id)
	gl.TexParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR)
	gl.TexParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR)
	gl.TexParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE)
	gl.TexParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE)
	gl.TexImage2D(gl.TEXTURE_2D, 0, gl.RGBA, int32(b.Dx()), int32(b.Dy()), 0,
		gl.RGBA, gl.UNSIGNED_BYTE, gl.Ptr(rgba.Pix))
	return texture{id: id, w: b.Dx(), h: b.Dy()}
}

// tiled uses nearest filtering: a pattern two pixels across smoothed is a colour, not a pattern.
func tiled(img image.Image) texture {
	t := upload(img)
	gl.BindTexture(gl.TEXTURE_2D, t.id)
	gl.TexParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.NEAREST)
	gl.TexParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.NEAREST)
	gl.TexParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.REPEAT)
	gl.TexParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.REPEAT)
	return t
}
