// Package card dibuja la tarjeta social de un proyecto o de una cuenta (1200 por 630) en Go puro: la biblioteca estándar de
// imágenes más las fuentes Go de golang.org/x/image, sin JavaScript ni navegador. Es sobria como el resto de jighub: lienzo
// claro, un acento cobalto, sin degradados ni resplandores; el estado del tronco va con icono y texto, nunca solo con color.
package card

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"strings"
	"sync"
	"unicode"

	"jighub/internal/marca"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// Tamaño de la tarjeta: el que piden Open Graph y las tarjetas grandes de Twitter.
const (
	W = 1200
	H = 630
)

// Estados del tronco que sabe pintar la tarjeta.
const (
	KindOK     = "ok"
	KindRed    = "peligro"
	KindNeutro = "neutro"
)

// Stat es un dato grande de la tarjeta: la cifra y, debajo, lo que cuenta.
type Stat struct{ Value, Label string }

// Data es todo lo que cambia la imagen. Dos Data iguales dan la misma imagen: Key sirve de ETag, de clave de caché y de versión
// en la dirección.
type Data struct {
	Kicker      string // «Public project», «Person», «Agent», «Organization»
	Prefix      string // «equipo/» en gris delante del nombre; vacío en cuentas
	Title       string // nombre del proyecto o de la cuenta
	Title2      string // segundo renglón del título; solo la tarjeta del sitio, cuyo título es una frase
	Description string // hasta dos líneas; solo la tarjeta del sitio la dibuja
	Stats       []Stat // datos grandes, por orden de importancia; entran cuatro como mucho
	Kind        string // KindOK | KindRed | KindNeutro: icono y color del renglón de las pruebas
	Headline    string // «All green»; vacío no dibuja nada
	Footer      string // la dirección corta, en mono
	Day         string // no se dibuja: cambia la versión de la dirección de un día a otro
}

// Key es un resumen estable de lo que se dibuja.
func (d Data) Key() string {
	h := sha256.New()
	h.Write([]byte(marca.Version()))
	parts := []string{d.Kicker, d.Prefix, d.Title, d.Title2, d.Description, d.Kind, d.Headline, d.Footer, d.Day}
	for _, st := range d.Stats {
		parts = append(parts, st.Value, st.Label)
	}
	for _, s := range parts {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:24]
}

// Colores del sistema de diseño, en sRGB (oklch de web/src/css/tokens.css, tema claro).
var (
	cLienzo    = rgb(0xF3, 0xF4, 0xF6)
	cPanel     = rgb(0xFF, 0xFF, 0xFF)
	cBorde     = rgb(0xD2, 0xD4, 0xD8)
	cTexto     = rgb(0x14, 0x16, 0x1B)
	cTexto2    = rgb(0x44, 0x48, 0x4E)
	cTexto3    = rgb(0x60, 0x63, 0x6A)
	cAccion    = rgb(0x15, 0x6C, 0xDD)
	cOK        = rgb(0x00, 0x6E, 0x30)
	cOKFondo   = rgb(0xDC, 0xF9, 0xE1)
	cRojo      = rgb(0xAC, 0x26, 0x2A)
	cRojoFondo = rgb(0xFF, 0xE7, 0xE6)
	cNeutro    = rgb(0x44, 0x48, 0x4E)
	cNeutroFon = rgb(0xEC, 0xEE, 0xF3)
)

func rgb(r, g, b uint8) color.RGBA { return color.RGBA{r, g, b, 255} }

// ---------- fuentes ----------

type style int

const (
	sReg style = iota
	sBold
	sMono
)

var (
	fontsOnce sync.Once
	fonts     [3]*sfnt.Font
	faceMu    sync.Mutex
	faceCache = map[[2]int]font.Face{}
)

func loadFonts() {
	for i, b := range [][]byte{goregular.TTF, gobold.TTF, gomono.TTF} {
		f, err := opentype.Parse(b)
		if err != nil {
			panic("card: fuente embebida inválida: " + err.Error())
		}
		fonts[i] = f
	}
}

func face(st style, size int) font.Face {
	fontsOnce.Do(loadFonts)
	faceMu.Lock()
	defer faceMu.Unlock()
	k := [2]int{int(st), size}
	if f, ok := faceCache[k]; ok {
		return f
	}
	f, err := opentype.NewFace(fonts[st], &opentype.FaceOptions{Size: float64(size), DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		panic("card: no se pudo crear la fuente: " + err.Error())
	}
	faceCache[k] = f
	return f
}

// nbsp une dos palabras que no se parten de renglón: «24 h».
const nbsp = '\u00a0'

// clean deja un texto dibujable: sin saltos ni controles, espacios colapsados y con «?» donde la fuente no tiene el glifo.
func clean(s string, st style) string {
	fontsOnce.Do(loadFonts)
	var buf sfnt.Buffer
	var b strings.Builder
	space := false
	for _, r := range s {
		if r != nbsp && (unicode.IsSpace(r) || unicode.IsControl(r)) {
			space = b.Len() > 0
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		if g, err := fonts[st].GlyphIndex(&buf, r); err != nil || g == 0 {
			r = '?'
		}
		b.WriteRune(r)
	}
	return b.String()
}

func width(f font.Face, s string) int { return font.MeasureString(f, s).Ceil() }

// maxRunes es más de lo que cabe en una línea de la tarjeta.
const maxRunes = 200

// fit recorta con «…» para que quepa en max píxeles.
func fit(f font.Face, s string, max int) string {
	if width(f, s) <= max {
		return s
	}
	rs := []rune(s)
	rs = rs[:min(len(rs), maxRunes)] // medir es lineal y se repite al quitar cada letra
	for len(rs) > 0 {
		rs = rs[:len(rs)-1]
		t := strings.TrimRight(string(rs), " ") + "…"
		if width(f, t) <= max {
			return t
		}
	}
	return ""
}

func isBreak(r rune) bool { return r == ' ' }

// wrap parte un texto en líneas de hasta max píxeles; si sobra texto, la última línea termina en «…».
func wrap(f font.Face, s string, max, lines int) []string {
	var out []string
	cur := ""
	if r := []rune(s); len(r) > maxRunes*lines {
		s = string(r[:maxRunes*lines])
	}
	words := strings.FieldsFunc(s, isBreak)
	for i := 0; i < len(words); i++ {
		w := words[i]
		try := w
		if cur != "" {
			try = cur + " " + w
		}
		if width(f, try) <= max {
			cur = try
			continue
		}
		if cur == "" { // una palabra más ancha que la línea
			cur = fit(f, w, max)
			continue
		}
		out = append(out, cur)
		cur = ""
		i--
		if len(out) == lines {
			break
		}
	}
	if len(out) < lines && cur != "" {
		out = append(out, cur)
		cur = ""
	}
	if len(out) == 0 {
		return nil
	}
	used := strings.Join(out, " ")
	if len(strings.FieldsFunc(used, isBreak)) < len(words) { // quedó texto fuera
		out[len(out)-1] = fit(f, strings.TrimRight(out[len(out)-1], " .,;:")+"…", max)
	}
	return out
}

func text(img *image.RGBA, f font.Face, s string, x, y int, c color.RGBA) {
	d := &font.Drawer{Dst: img, Src: image.NewUniform(c), Face: f, Dot: fixed.P(x, y)}
	d.DrawString(s)
}

// ---------- formas con borde suave (distancia con signo) ----------

func clamp01(v float64) float64 { return math.Max(0, math.Min(1, v)) }

func over(img *image.RGBA, x, y int, c color.RGBA, a float64) {
	if a <= 0 || !image.Pt(x, y).In(img.Rect) {
		return
	}
	o := img.RGBAAt(x, y)
	mix := func(b, f uint8) uint8 { return uint8(math.Round(float64(b)*(1-a) + float64(f)*a)) }
	img.SetRGBA(x, y, color.RGBA{mix(o.R, c.R), mix(o.G, c.G), mix(o.B, c.B), 255})
}

// paint rellena donde sd(x, y) < 0 con un borde de un píxel suavizado.
func paint(img *image.RGBA, bb image.Rectangle, c color.RGBA, sd func(x, y float64) float64) {
	for y := bb.Min.Y - 1; y < bb.Max.Y+1; y++ {
		for x := bb.Min.X - 1; x < bb.Max.X+1; x++ {
			over(img, x, y, c, clamp01(0.5-sd(float64(x)+0.5, float64(y)+0.5)))
		}
	}
}

func rrectSD(r image.Rectangle, rad float64) func(x, y float64) float64 {
	cx, cy := float64(r.Min.X+r.Max.X)/2, float64(r.Min.Y+r.Max.Y)/2
	hx, hy := float64(r.Dx())/2-rad, float64(r.Dy())/2-rad
	return func(x, y float64) float64 {
		qx, qy := math.Abs(x-cx)-hx, math.Abs(y-cy)-hy
		return math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) + math.Min(math.Max(qx, qy), 0) - rad
	}
}

func fillRRect(img *image.RGBA, r image.Rectangle, rad float64, c color.RGBA) {
	paint(img, r, c, rrectSD(r, rad))
}

// strokeRRect dibuja solo el borde de w píxeles, hacia dentro.
func strokeRRect(img *image.RGBA, r image.Rectangle, rad, w float64, c color.RGBA) {
	sd := rrectSD(r, rad)
	paint(img, r, c, func(x, y float64) float64 {
		d := sd(x, y)
		return math.Max(d, -d-w)
	})
}

func fillCircle(img *image.RGBA, cx, cy, rad float64, c color.RGBA) {
	bb := image.Rect(int(cx-rad)-1, int(cy-rad)-1, int(cx+rad)+2, int(cy+rad)+2)
	paint(img, bb, c, func(x, y float64) float64 { return math.Hypot(x-cx, y-cy) - rad })
}

// stroke traza un segmento con extremos redondos.
func stroke(img *image.RGBA, x0, y0, x1, y1, w float64, c color.RGBA) {
	bb := image.Rect(int(math.Min(x0, x1)-w)-1, int(math.Min(y0, y1)-w)-1, int(math.Max(x0, x1)+w)+2, int(math.Max(y0, y1)+w)+2)
	dx, dy := x1-x0, y1-y0
	l2 := dx*dx + dy*dy
	paint(img, bb, c, func(x, y float64) float64 {
		t := 0.0
		if l2 > 0 {
			t = clamp01(((x-x0)*dx + (y-y0)*dy) / l2)
		}
		return math.Hypot(x-(x0+t*dx), y-(y0+t*dy)) - w/2
	})
}

// ---------- la tarjeta ----------

// Render dibuja la tarjeta y devuelve el PNG.
func Render(d Data) ([]byte, error) {
	const m = 72
	img := image.NewRGBA(image.Rect(0, 0, W, H))
	draw.Draw(img, img.Bounds(), image.NewUniform(cLienzo), image.Point{}, draw.Src)

	// Cabecera: la marca a la izquierda y el tipo de página a la derecha.
	const brand = 0.27 // de las ascendentes a la línea base, 44 px: de 70 a 114
	marca.Logo.Paint(img, m-20*brand, 70-40*brand, brand, cTexto)
	if k := clean(d.Kicker, sReg); k != "" {
		f := face(sReg, 24)
		w := width(f, k) + 40
		pill := image.Rect(W-m-w, 70, W-m, 114)
		fillRRect(img, pill, 22, cPanel)
		strokeRRect(img, pill, 22, 2, cBorde)
		text(img, f, k, pill.Min.X+20, 100, cTexto2)
	}

	// Título: «equipo / » en gris y el nombre en tinta; baja de tamaño antes de recortar.
	prefix, title := clean(d.Prefix, sBold), clean(d.Title, sBold)
	title2 := clean(d.Title2, sBold)
	maxW := W - 2*m
	var tf font.Face
	for _, size := range []int{80, 72, 64, 56, 48, 44} {
		tf = face(sBold, size)
		if width(tf, prefix)+width(tf, title) <= maxW && width(tf, title2) <= maxW {
			break
		}
	}
	if width(tf, prefix)+width(tf, title) > maxW {
		if width(tf, prefix) > maxW/3 {
			prefix = fit(tf, prefix, maxW/3)
		}
		title = fit(tf, title, maxW-width(tf, prefix))
	}
	titleY := 232
	if len(d.Stats) == 0 && d.Description == "" && title2 == "" {
		titleY = 340 // solo el nombre: centrado
	}
	text(img, tf, prefix, m, titleY, cTexto3)
	text(img, tf, title, m+width(tf, prefix), titleY, cTexto)

	descY := 300
	if title2 != "" {
		text(img, tf, fit(tf, title2, maxW), m, 320, cTexto)
		descY = 408
	}

	// Descripción: dos líneas como mucho.
	df := face(sReg, 34)
	for i, ln := range wrap(df, clean(d.Description, sReg), maxW, 2) {
		text(img, df, ln, m, descY+i*48, cTexto2)
	}

	drawStats(img, d.Stats)

	if d.Headline != "" {
		drawStatus(img, d)
	}

	if f := clean(d.Footer, sMono); f != "" {
		mf := face(sMono, 24)
		text(img, mf, fit(mf, f, maxW), m, 594, cTexto3)
	}

	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// drawStats pone los datos grandes en columnas. Con más de tres se estrechan; el cuarto cae si sus cifras no caben.
func drawStats(img *image.RGBA, stats []Stat) {
	const m, gap = 72, 24
	stats = stats[:min(len(stats), 4)]
	if len(stats) == 0 {
		return
	}
	var vf font.Face
	var colW int
	for {
		colW = (W - 2*m) / max(len(stats), 3)
		fits := false
		for _, size := range []int{88, 76, 64} {
			vf, fits = face(sBold, size), true
			for _, st := range stats {
				fits = fits && width(vf, clean(st.Value, sBold)) <= colW-gap
			}
			if fits {
				break
			}
		}
		if fits || len(stats) <= 3 {
			break
		}
		stats = stats[:len(stats)-1]
	}
	lf := face(sReg, 26)
	for i, st := range stats {
		x := m + i*colW
		text(img, vf, fit(vf, clean(st.Value, sBold), colW-gap), x, 390, cTexto)
		for j, ln := range wrap(lf, clean(st.Label, sReg), colW-gap, 2) {
			text(img, lf, ln, x, 436+j*34, cTexto2)
		}
	}
}

// drawStatus pinta el renglón de las pruebas, con icono y texto además del color.
func drawStatus(img *image.RGBA, d Data) {
	const m, icx, icy = 72, 90.0, 528.0
	fg, bg := cNeutro, cNeutroFon
	switch d.Kind {
	case KindOK:
		fg, bg = cOK, cOKFondo
	case KindRed:
		fg, bg = cRojo, cRojoFondo
	}
	fillCircle(img, icx, icy, 18, bg)
	switch d.Kind {
	case KindOK:
		stroke(img, icx-7, icy+1, icx-2, icy+6, 4, fg)
		stroke(img, icx-2, icy+6, icx+8, icy-6, 4, fg)
	case KindRed:
		stroke(img, icx-6, icy-6, icx+6, icy+6, 4, fg)
		stroke(img, icx-6, icy+6, icx+6, icy-6, 4, fg)
	default:
		stroke(img, icx-7, icy, icx+7, icy, 4, fg)
	}
	hf := face(sBold, 30)
	x := m + 52
	text(img, hf, fit(hf, clean(d.Headline, sBold), W-m-x), x, 539, fg)
}
