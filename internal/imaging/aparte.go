package imaging

// WebP y GIF se decodifican en un proceso aparte (internal/pintor, «jighub pintar»): lo que reservan sus decodificadores no se
// calcula desde las cabeceras, así que corren donde pasarse de memoria o de procesador mata a ese proceso y a ninguno más. Allí
// la imagen se reduce antes de volver y lo que llega son píxeles sueltos, sin metadatos ni nada más del archivo: aquí no se
// vuelve a decodificar nada.

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"math"
	"time"

	"golang.org/x/image/webp"

	"jighub/internal/pintor"
)

const (
	decodeOp = "imaging.decode"

	maxChildPixels = 12_600_000 // WebP con pérdida y GIF: cabe una foto de 4032×3024
	maxChildHeavy  = 8_000_000  // WebP sin pérdida o con transparencia: 4 bytes por píxel, o el doble, al decodificar
	// childOutPixels es lo más grande que devuelve el hijo. Con 1280×2560 una portada no pierde nada, y las demás salidas
	// (foto, logo) son menores.
	childOutPixels = 1280 * 2560
	// childCPU es el procesador de una decodificación, también con un solo pintor: no es texto que se repita en cada visita.
	childCPU = 2 * time.Second
)

func init() {
	pintor.Register(decodeOp, decodeHere)
	pintor.CPU(decodeOp, childCPU)
}

// job es lo que el padre ya leyó de las cabeceras.
type job struct {
	Format        Format
	Width, Height int
}

// pixels es la imagen decodificada y reducida: RGBA premultiplicado, 4 bytes por píxel y sin relleno entre filas.
type pixels struct {
	Width, Height int
	Pix           []byte
}

// Degraded hace que el pintor no la guarde en su memoria de resultados: son los píxeles de una persona.
func (pixels) Degraded() bool { return true }

// decodeApart pide al proceso aparte que decodifique data, ya admitida por Inspect.
func decodeApart(ctx context.Context, data []byte, h Header) (*image.RGBA, error) {
	j := job{Format: h.Format, Width: h.Width, Height: h.Height}
	p, err := pintor.Do(ctx, decodeOp, data, j, func() (pixels, error) { return decodeHere(data, j) })
	switch {
	case errors.Is(err, pintor.ErrBusy):
		return nil, ErrBusy
	case errors.Is(err, pintor.ErrNotPainted):
		return nil, ErrCostly
	case err != nil:
		return nil, ErrBroken
	}
	if p.Width <= 0 || p.Height <= 0 || p.Width > childOutPixels/p.Height || len(p.Pix) != 4*p.Width*p.Height {
		return nil, ErrBroken
	}
	return &image.RGBA{Pix: p.Pix, Stride: 4 * p.Width, Rect: image.Rect(0, 0, p.Width, p.Height)}, nil
}

// decodeHere corre en el proceso aparte (o aquí, sin pintor instalado, en las pruebas). De un GIF animado sale solo el primer
// fotograma; un WebP animado no llega: Inspect lo rechaza.
func decodeHere(data []byte, j job) (pixels, error) {
	var src image.RGBA64Image
	switch j.Format {
	case GIF:
		frame, err := gif.Decode(bytes.NewReader(data)) // solo el primero
		if err != nil {
			return pixels{}, err
		}
		p, ok := frame.(*image.Paletted)
		if !ok {
			return pixels{}, ErrBroken
		}
		src = onScreen{frame: p, screen: image.Rect(0, 0, j.Width, j.Height)}
	case WebP:
		img, err := webp.Decode(bytes.NewReader(data))
		if err != nil {
			return pixels{}, err
		}
		switch m := img.(type) {
		case *image.YCbCr:
			src = videoRange{YCbCr: m}
		case *image.NYCbCrA:
			src = videoRange{YCbCr: &m.YCbCr, alpha: m}
		case *image.NRGBA:
			src = m
		default:
			return pixels{}, ErrBroken
		}
	default:
		return pixels{}, ErrFormat
	}
	if b := src.Bounds(); b.Dx() != j.Width || b.Dy() != j.Height || b.Empty() {
		return pixels{}, ErrBroken
	}
	w, h := j.Width, j.Height
	if px := float64(w) * float64(h); px > childOutPixels {
		s := math.Sqrt(childOutPixels / px)
		w, h = max(int(float64(w)*s), 1), max(int(float64(h)*s), 1)
	}
	out := reduce(src, src.Bounds(), w, h, false)
	return pixels{Width: w, Height: h, Pix: out.Pix}, nil
}

// onScreen pone el primer fotograma de un GIF en su pantalla: lo que el fotograma no cubre es transparente.
type onScreen struct {
	frame  *image.Paletted
	screen image.Rectangle
}

func (s onScreen) ColorModel() color.Model { return color.RGBA64Model }
func (s onScreen) Bounds() image.Rectangle { return s.screen }
func (s onScreen) At(x, y int) color.Color { return s.RGBA64At(x, y) }

func (s onScreen) RGBA64At(x, y int) color.RGBA64 {
	if !(image.Point{X: x, Y: y}).In(s.frame.Rect) {
		return color.RGBA64{}
	}
	return s.frame.RGBA64At(x, y)
}

// videoRange lee los planos de un WebP con pérdida como lo que son: BT.601 de rango de video (16 a 235). image.YCbCr los toma
// por los de un JPEG (0 a 255) y los colores salen lavados.
type videoRange struct {
	*image.YCbCr
	alpha *image.NYCbCrA // nil: opaca
}

func (v videoRange) At(x, y int) color.Color { return v.RGBA64At(x, y) }

func (v videoRange) RGBA64At(x, y int) color.RGBA64 {
	i, c := v.YOffset(x, y), v.COffset(x, y)
	l, cb, cr := 298*(int(v.Y[i])-16), int(v.Cb[c])-128, int(v.Cr[c])-128
	a := uint32(255)
	if v.alpha != nil {
		a = uint32(v.alpha.A[v.alpha.AOffset(x, y)])
	}
	premultiplied := func(n int) uint16 { return uint16(uint32(min(max((n+128)>>8, 0), 255)) * a * 0x101 / 255) }
	return color.RGBA64{
		R: premultiplied(l + 409*cr),
		G: premultiplied(l - 100*cb - 208*cr),
		B: premultiplied(l + 516*cb),
		A: uint16(a * 0x101),
	}
}
