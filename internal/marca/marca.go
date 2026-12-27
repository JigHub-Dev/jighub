// Package marca son los dibujos de jighub: el logo (el «Un punto» original, la j y la i con un solo punto) y la mascota (la
// ardilla). Son los SVG de dibujo/, copiados tal cual; cambiar de logo es cambiar los archivos logo*.svg. De ellos salen, al
// vuelo, las cabeceras, la portada, la entrada, el favicon, los iconos instalables, el correo, la tarjeta social y la muestra
// de la ayuda: no hay imágenes exportadas que puedan quedarse atrás. La mascota sale solo en el 404 y en la bienvenida, y
// nunca pegada al nombre.
package marca

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/binary"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"html"
	"image"
	"image/color"
	"image/png"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/image/vector"
)

//go:embed dibujo/*.svg
var files embed.FS

// Drawing es uno de los dibujos: su caja y lo que lleva dentro, en tinta currentColor.
type Drawing struct {
	X, Y, W, H float64
	inner      string
}

var (
	// Logo es el símbolo «ji» junto a la palabra «jighub».
	Logo = load("logo")
	// Simbolo es «ji» solo: donde no cabe el nombre y en los iconos instalables.
	Simbolo = load("logo-simbolo")
	// Simbolo16 es «ji» redibujado para 16 px: la pestaña.
	Simbolo16 = load("logo-simbolo-16")
	// Mascota404 es la de «No encontramos esa página»: la cola hace una interrogación.
	Mascota404 = load("mascota-404")
	// MascotaBienvenida es la ardilla con detalle: la bienvenida de una cuenta nueva.
	MascotaBienvenida = load("mascota-bienvenida")
)

var rootTag = regexp.MustCompile(`(?s)^<svg [^>]*viewBox="(\S+) (\S+) (\S+) (\S+)"[^>]*>(.*)</svg>\s*$`)

func load(name string) Drawing {
	b, err := files.ReadFile("dibujo/" + name + ".svg")
	if err != nil {
		panic("marca: " + err.Error())
	}
	m := rootTag.FindStringSubmatch(string(b))
	if m == nil {
		panic("marca: " + name + ".svg no es un <svg> con viewBox")
	}
	n := func(s string) float64 {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil {
			panic("marca: " + name + ".svg: " + err.Error())
		}
		return v
	}
	return Drawing{X: n(m[1]), Y: n(m[2]), W: n(m[3]), H: n(m[4]), inner: m[5]}
}

func num(v float64) string { return strconv.FormatFloat(math.Round(v*1000)/1000, 'f', -1, 64) }

// SVG es el dibujo para ponerlo en una página, de height píxeles de alto. Lleva ancho y alto para no mover nada al cargar. Con
// label es una imagen con ese nombre accesible; sin él es decorativo (el nombre lo pone quien lo envuelve).
func (d Drawing) SVG(class string, height float64, label string) string {
	name := `aria-hidden="true" focusable="false"`
	if label != "" {
		name = `role="img" aria-label="` + html.EscapeString(label) + `"`
	}
	return fmt.Sprintf(`<svg class="%s" viewBox="%s %s %s %s" width="%s" height="%s" fill="currentColor" overflow="visible" %s>%s</svg>`,
		html.EscapeString(class), num(d.X), num(d.Y), num(d.W), num(d.H), num(math.Round(height*d.W/d.H*10)/10), num(height), name, d.inner)
}

// ---------- mapa de bits ----------
//
// Solo lo que usan los dibujos del logo, que son los que se rasterizan: <g transform="translate() scale()">, <path> relleno o
// trazado y <rect> redondeado.

type pt struct{ x, y float64 }

// layer es una pieza lista para pintar: sus contornos se unen por su giro.
type layer [][]pt

type element struct {
	XMLName   xml.Name
	Transform string    `xml:"transform,attr"`
	D         string    `xml:"d,attr"`
	Fill      string    `xml:"fill,attr"`
	Width     float64   `xml:"stroke-width,attr"`
	X         float64   `xml:"x,attr"`
	Y         float64   `xml:"y,attr"`
	W         float64   `xml:"width,attr"`
	H         float64   `xml:"height,attr"`
	R         float64   `xml:"rx,attr"`
	Children  []element `xml:",any"`
}

var transform = regexp.MustCompile(`^translate\((\S+) (\S+)\)(?: scale\((\S+)\))?$`)

func (d Drawing) layers() []layer {
	var root element
	if err := xml.Unmarshal([]byte("<g>"+d.inner+"</g>"), &root); err != nil {
		panic("marca: " + err.Error())
	}
	var out []layer
	var walk func(e element, dx, dy, sc float64)
	walk = func(e element, dx, dy, sc float64) {
		if e.Transform != "" {
			m := transform.FindStringSubmatch(e.Transform)
			if m == nil {
				panic("marca: transform sin soporte: " + e.Transform)
			}
			dx, dy = dx+sc*parse(m[1]), dy+sc*parse(m[2])
			if m[3] != "" {
				sc *= parse(m[3])
			}
		}
		var l layer
		switch e.XMLName.Local {
		case "g":
			for _, c := range e.Children {
				walk(c, dx, dy, sc)
			}
			return
		case "path":
			l = flatten(e.D)
			if e.Fill == "none" {
				l = strokeOutline(l, e.Width)
			}
		case "rect":
			if e.Fill == "none" {
				h := e.Width / 2
				l = layer{
					roundRect(e.X-h, e.Y-h, e.W+e.Width, e.H+e.Width, e.R+h, false),
					roundRect(e.X+h, e.Y+h, e.W-e.Width, e.H-e.Width, max(e.R-h, 0), true),
				}
			} else {
				l = layer{roundRect(e.X, e.Y, e.W, e.H, e.R, false)}
			}
		default:
			panic("marca: elemento sin soporte: " + e.XMLName.Local)
		}
		for _, poly := range l {
			for i, p := range poly {
				poly[i] = pt{dx + p.x*sc, dy + p.y*sc}
			}
		}
		out = append(out, l)
	}
	walk(root, 0, 0, 1)
	return out
}

func parse(s string) float64 {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		panic("marca: número ilegible: " + err.Error())
	}
	return v
}

// strokeOutline son los contornos de un trazo de ancho width: extremos rectos y uniones redondas.
func strokeOutline(lines [][]pt, width float64) layer {
	h := width / 2
	var out layer
	for _, line := range lines {
		for i := 1; i < len(line); i++ {
			a, b := line[i-1], line[i]
			l := math.Hypot(b.x-a.x, b.y-a.y)
			if l == 0 {
				continue
			}
			nx, ny := -(b.y-a.y)/l*h, (b.x-a.x)/l*h
			out = append(out, []pt{{a.x + nx, a.y + ny}, {b.x + nx, b.y + ny}, {b.x - nx, b.y - ny}, {a.x - nx, a.y - ny}})
			if i < len(line)-1 {
				out = append(out, roundRect(b.x-h, b.y-h, width, width, h, false))
			}
		}
	}
	return out
}

func roundRect(x, y, w, h, r float64, hole bool) []pt {
	r = min(r, w/2, h/2)
	const steps = 16
	var out []pt
	for q, c := range []pt{{x + w - r, y + h - r}, {x + r, y + h - r}, {x + r, y + r}, {x + w - r, y + r}} {
		for i := 0; i <= steps; i++ {
			a := (float64(q) + float64(i)/steps) * math.Pi / 2
			out = append(out, pt{c.x + r*math.Cos(a), c.y + r*math.Sin(a)})
		}
	}
	if !hole {
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	return out
}

var pathCommand = regexp.MustCompile(`([MHVQ])([^MHVQ]*)`)

// flatten lee un trazo con M, H, V y Q absolutos como puntos, un corte por «M».
func flatten(d string) [][]pt {
	var out [][]pt
	var cur pt
	add := func(p pt) {
		cur = p
		out[len(out)-1] = append(out[len(out)-1], p)
	}
	for _, m := range pathCommand.FindAllStringSubmatch(d, -1) {
		var v []float64
		for _, f := range strings.Fields(m[2]) {
			v = append(v, parse(f))
		}
		switch m[1] {
		case "M":
			cur = pt{v[0], v[1]}
			out = append(out, []pt{cur})
		case "H":
			add(pt{v[0], cur.y})
		case "V":
			add(pt{cur.x, v[0]})
		case "Q":
			from, c, to := cur, pt{v[0], v[1]}, pt{v[2], v[3]}
			const steps = 24
			for i := 1; i <= steps; i++ {
				t := float64(i) / steps
				u := 1 - t
				add(pt{u*u*from.x + 2*u*t*c.x + t*t*to.x, u*u*from.y + 2*u*t*c.y + t*t*to.y})
			}
		}
	}
	return out
}

// Paint pinta el dibujo en img: el punto (0, 0) del dibujo cae en (x, y) y cada unidad mide scale píxeles.
func (d Drawing) Paint(img *image.RGBA, x, y, scale float64, ink color.Color) {
	paintLayers(img, d.layers(), x, y, scale, ink)
}

func paintLayers(img *image.RGBA, layers []layer, x, y, scale float64, ink color.Color) {
	b := img.Bounds()
	for _, l := range layers {
		z := vector.NewRasterizer(b.Dx(), b.Dy())
		for _, poly := range l {
			for i, p := range poly {
				px, py := float32(x+p.x*scale), float32(y+p.y*scale)
				if i == 0 {
					z.MoveTo(px, py)
				} else {
					z.LineTo(px, py)
				}
			}
			z.ClosePath()
		}
		z.Draw(img, b, image.NewUniform(ink), image.Point{})
	}
}

// ---------- favicon e iconos ----------

// Los de la portada: verde casi negro y hueso.
var (
	ink   = color.NRGBA{0x1e, 0x23, 0x1f, 0xff}
	paper = color.NRGBA{0xe2, 0xe7, 0xe0, 0xff}
)

func hexColor(c color.NRGBA) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }

// Favicon es el SVG de la pestaña: el símbolo de 16, con la tinta según el tema del navegador.
func Favicon() []byte {
	return []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="currentColor">` +
		`<style>svg{color:` + hexColor(ink) + `}@media (prefers-color-scheme:dark){svg{color:` + hexColor(paper) + `}}</style>` +
		Simbolo16.inner + `</svg>`)
}

// AppSVG es el símbolo en su baldosa, de size píxeles de lado.
func AppSVG(size int) []byte {
	return fmt.Appendf(nil, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="-20 -20.5 104 104">`+
		`<rect x="-20" y="-20.5" width="104" height="104" rx="23" fill="%s"/><g fill="%s" color="%s">%s</g></svg>`, // idioma: no: marcado SVG
		size, size, hexColor(ink), hexColor(paper), hexColor(paper), Simbolo.inner)
}

func encode(img image.Image) []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		panic("marca: " + err.Error())
	}
	return b.Bytes()
}

// plate es un fondo de la portada de w por h píxeles con las esquinas de radio r.
func plate(w, h int, r float64) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	paintLayers(img, []layer{{roundRect(0, 0, float64(w), float64(h), r, false)}}, 0, 0, 1, ink)
	return img
}

// tile es una baldosa cuadrada con d centrado: radius y height van en fracciones del lado.
func tile(d Drawing, size int, radius, height float64) []byte {
	side := float64(size)
	img := plate(size, size, radius*side)
	sc := height * side / d.H
	d.Paint(img, side/2-(d.X+d.W/2)*sc, side/2-(d.Y+d.H/2)*sc, sc, paper)
	return encode(img)
}

// mailImage es el logo para el correo, al doble de como se ve (133 por 51): sobre su fondo, que un cliente en oscuro no lo
// pierde. El dibujo empieza en (20, 40) de su caja.
func mailImage() []byte {
	const sc = 0.3
	img := plate(266, 102, 18)
	Logo.Paint(img, 22-20*sc, 18-40*sc, sc, paper)
	return encode(img)
}

// ico junta varios PNG cuadrados en un .ico.
func ico(sizes []int, pngs [][]byte) []byte {
	le := binary.LittleEndian
	out := le.AppendUint16(le.AppendUint16(le.AppendUint16(nil, 0), 1), uint16(len(sizes)))
	offset := 6 + 16*len(sizes)
	for i, s := range sizes {
		out = append(out, byte(s), byte(s), 0, 0)
		out = le.AppendUint16(le.AppendUint16(out, 1), 32)
		out = le.AppendUint32(le.AppendUint32(out, uint32(len(pngs[i]))), uint32(offset))
		offset += len(pngs[i])
	}
	for _, p := range pngs {
		out = append(out, p...)
	}
	return out
}

// Files son los archivos de imagen que se sirven, por nombre. Se dibujan una vez, al pedirlos.
var Files = sync.OnceValue(func() map[string][]byte {
	sizes := []int{16, 32, 48}
	var tab [][]byte
	for _, s := range sizes {
		tab = append(tab, tile(Simbolo16, s, 0.19, 1))
	}
	return map[string][]byte{
		"favicon.svg":   Favicon(),
		"favicon.ico":   ico(sizes, tab),
		"icono-192.png": tile(Simbolo, 192, 0.22, 0.64),
		"icono-512.png": tile(Simbolo, 512, 0.22, 0.64),
		// A sangre y con el dibujo dentro del círculo seguro (80 %).
		"icono-maskable-512.png": tile(Simbolo, 512, 0, 0.58),
		"apple-touch-icon.png":   tile(Simbolo, 180, 0, 0.64), // iOS redondea las esquinas
		"logo-correo.png":        mailImage(),
	}
})

// Version cambia cuando cambia el logo: entra en las claves de lo que se cachea y lo lleva dentro.
var Version = sync.OnceValue(func() string {
	sum := sha256.Sum256([]byte(Logo.inner + Simbolo.inner + Simbolo16.inner))
	return hex.EncodeToString(sum[:4])
})
