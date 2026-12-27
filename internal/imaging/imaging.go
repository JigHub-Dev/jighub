// Package imaging es la única puerta por la que se decodifica una imagen que sube una persona (portada, foto de perfil, logo de
// aplicación). Acota la memoria: lee primero solo las cabeceras, calcula lo que costará decodificarla y reducirla, la rechaza si
// no cabe y la aparta en tope.Heavy antes de decodificar. Además deja pasar pocas a la vez y una por persona.
//
// JPEG y PNG se decodifican aquí. WebP y GIF, solo donde se piden (Limits.WebPGIF) y en un proceso aparte (aparte.go): su
// memoria no se calcula desde las cabeceras.
package imaging

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

// MaxCost es lo más que puede costar en memoria una imagen, aunque el servidor tenga más: cabe en la parte de una persona del
// reparto de la instalación de 768 MB.
const MaxCost = 112 << 20

const (
	turnSlots = 2 // imágenes a la vez en todo el servidor
	turnEach  = 1 // y por persona
	turnWait  = 5 * time.Second
)

const maxScans = 100 // un progresivo normal tiene alrededor de 10; cada pasada recorre la imagen entera

var turns = tope.New(turnSlots, turnEach, turnWait)

// Error es un rechazo con el texto que ve la persona.
type Error string

func (e Error) Error() string { return string(e) }

// UserMessage es lo que se le dice a la persona.
func (e Error) UserMessage() string { return string(e) }

// traducciones son los rechazos de este paquete en los dos idiomas.
var traducciones = map[Error]idioma.Texto{
	ErrAnimated: textos.ProyectoBaseBImagenAnimada,
	ErrHeavy:    textos.ProyectoBaseBImagenPesada,
	ErrCostly:   textos.ProyectoBaseBImagenCostosa,
	ErrBusy:     textos.ProyectoBaseBImagenOcupado,
	ErrFormat:   textos.ProyectoBaseBImagenFormato,
	ErrBroken:   textos.ProyectoBaseBImagenRota,
	ErrPixels:   textos.ProyectoBaseBImagenPixeles,
	ErrDepth:    textos.ProyectoBaseBImagenProfundidad,
	ErrCMYK:     textos.ProyectoBaseBImagenCMYK,
	ErrSampling: textos.ProyectoBaseBImagenMuestreo,
	ErrScans:    textos.ProyectoBaseBImagenPasadas,
}

// Mensaje es el rechazo en el idioma de ctx.
func (e Error) Mensaje(ctx context.Context) string {
	if t, ok := traducciones[e]; ok {
		return t.T(ctx)
	}
	return string(e)
}

const (
	ErrAnimated = Error("Ese WebP es animado. Guárdalo como imagen fija y vuelve a subirlo.")                                                                                              // idioma: no: el inglés está en textos (traducciones)
	ErrHeavy    = Error("Como WebP o GIF la imagen tiene demasiados píxeles: como mucho 12 megapíxeles, y 8 si es un WebP sin pérdida o con transparencia. Redúcela o guárdala como JPG.") // idioma: no: el inglés está en textos (traducciones)
	ErrCostly   = Error("No pudimos leer la imagen: cuesta demasiado decodificarla. Redúcela o guárdala como JPG o PNG.")                                                                  // idioma: no: el inglés está en textos (traducciones)
	ErrBusy     = Error("Hay otras imágenes en proceso. Espera unos segundos y prueba otra vez.")                                                                                          // idioma: no: el inglés está en textos (traducciones)
	ErrFormat   = Error("Usa JPG o PNG.")                                                                                                                                                  // idioma: no: el inglés está en textos (traducciones)
	ErrBroken   = Error("No pudimos leer la imagen: el archivo está dañado.")                                                                                                              // idioma: no: el inglés está en textos (traducciones)
	ErrPixels   = Error("La imagen tiene demasiados píxeles. Redúcela y vuelve a subirla.")                                                                                                // idioma: no: el inglés está en textos (traducciones)
	ErrDepth    = Error("La imagen usa 16 bits por canal. Guárdala en 8 bits y vuelve a subirla.")                                                                                         // idioma: no: el inglés está en textos (traducciones)
	ErrCMYK     = Error("La imagen está en CMYK (colores de imprenta). Guárdala en RGB y vuelve a subirla.")                                                                               // idioma: no: el inglés está en textos (traducciones)
	ErrSampling = Error("Ese JPEG usa un muestreo de color poco común. Vuelve a guardarlo como JPEG normal y súbelo otra vez.")                                                            // idioma: no: el inglés está en textos (traducciones)
	ErrScans    = Error("Ese JPEG progresivo tiene demasiadas pasadas. Vuelve a guardarlo como JPEG normal y súbelo otra vez.")                                                            // idioma: no: el inglés está en textos (traducciones)
)

// Format es un formato admitido; se reconoce por el contenido, nunca por el nombre.
type Format uint8

const (
	JPEG Format = iota + 1
	PNG
	GIF
	WebP
)

// Limits es lo que admite cada clase de imagen.
type Limits struct {
	MaxSide   int   // también: al reducir se recorre por filas y una tira larguísima no tiene sentido
	MaxPixels int64 // de la imagen subida
	Output    int   // píxeles de la imagen más grande que se va a guardar
	WebPGIF   bool  // además de JPG y PNG, admite WebP y GIF
}

// Header es lo que se sabe de una imagen sin decodificar sus píxeles.
type Header struct {
	Format        Format
	Width, Height int   // tal como está guardada, sin enderezar
	Orientation   int   // etiqueta EXIF, 1 a 8
	Cost          int64 // bytes que costará decodificarla, reducirla y volver a codificarla
}

// Inspect lee las cabeceras de data y la admite o no según lim. No reserva memoria para los píxeles.
func Inspect(data []byte, lim Limits) (Header, error) {
	h := Header{Orientation: 1}
	var cfg image.Config
	var err error
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		h.Format = PNG
		// IHDR primero: el decodificador salta bloques desconocidos antes, y aquí se leen sus campos por posición.
		if len(data) < 33 || string(data[8:16]) != "\x00\x00\x00\x0dIHDR" {
			return h, ErrBroken
		}
		cfg, err = png.DecodeConfig(bytes.NewReader(data))
	case bytes.HasPrefix(data, []byte("\xff\xd8\xff")):
		h.Format = JPEG
		cfg, err = jpeg.DecodeConfig(bytes.NewReader(data))
		h.Orientation = exifOrientation(data)
	case lim.WebPGIF && (bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a"))):
		h.Format = GIF
		cfg.Width, cfg.Height, _, _ = HeaderSize(data)
	case lim.WebPGIF && len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		h.Format = WebP
		cfg.Width, cfg.Height, _, _ = HeaderSize(data)
	default:
		return h, ErrFormat
	}
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return h, ErrBroken
	}
	h.Width, h.Height = cfg.Width, cfg.Height
	px := int64(cfg.Width) * int64(cfg.Height)
	if cfg.Width > lim.MaxSide || cfg.Height > lim.MaxSide || px > lim.MaxPixels {
		return h, ErrPixels
	}
	var decode int64
	switch h.Format {
	case PNG:
		decode, err = pngCost(data, cfg)
	case JPEG:
		decode, err = jpegCost(data, cfg)
	case GIF, WebP:
		most := int64(maxChildPixels)
		if h.Format == WebP {
			info := webpInfo(data)
			if info.animated {
				return h, ErrAnimated
			}
			if info.heavy {
				most = maxChildHeavy
			}
			h.Orientation = info.orientation
		}
		if px > most {
			return h, ErrHeavy
		}
		// Aquí solo llegan los píxeles ya reducidos, con sus copias al recibirlos del proceso aparte; la memoria de decodificar
		// es la del hijo (tope.PainterMemory).
		decode = 5 * 4 * min(px, childOutPixels)
	}
	if err != nil {
		return h, err
	}
	// Además: el archivo, la imagen reducida, su copia enderezada y el codificador.
	h.Cost = decode + int64(len(data)) + 10*int64(lim.Output) + 1<<20
	return h, nil
}

// Image es una imagen ya decodificada, con su turno y su memoria apartada hasta Close.
type Image struct {
	src     image.RGBA64Image // de WebP y GIF puede venir ya reducida
	w, h    int               // tamaño de la imagen subida, sin enderezar
	o       int
	release func()
}

// Open comprueba y decodifica data, que ya está leída entera: el turno no espera a la red. Devuelve un Error con el texto para la
// persona, *tope.MemoryError si no hay memoria o el error del contexto.
func Open(ctx context.Context, data []byte, lim Limits) (*Image, error) {
	endTurn, got := turns.Acquire(ctx)
	if !got {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return nil, ErrBusy
	}
	ok := false
	free := func() {}
	defer func() {
		if !ok {
			free()
			endTurn()
		}
	}()
	h, err := Inspect(data, lim)
	if err != nil {
		return nil, err
	}
	if h.Cost > MaxCost {
		return nil, ErrPixels
	}
	_, release, err := tope.Heavy.Reserve(ctx, h.Cost)
	if err != nil {
		return nil, err
	}
	free = release
	var img image.Image
	switch h.Format {
	case PNG:
		img, err = png.Decode(bytes.NewReader(data))
	case JPEG:
		img, err = jpeg.Decode(bytes.NewReader(data))
	case GIF, WebP:
		apart, failed := decodeApart(ctx, data, h)
		if failed != nil {
			return nil, failed
		}
		img = apart
	}
	if err != nil {
		return nil, ErrBroken
	}
	src, is := img.(image.RGBA64Image)
	if !is || src.Bounds().Empty() {
		return nil, ErrBroken
	}
	ok = true
	return &Image{src: src, w: h.Width, h: h.Height, o: h.Orientation, release: func() { free(); endTurn() }}, nil
}

// Close suelta la memoria y el turno.
func (m *Image) Close() {
	m.src = nil
	m.release()
}

// Size es el ancho y el alto de la imagen subida, ya enderezados.
func (m *Image) Size() (int, int) {
	if m.o >= 5 {
		return m.h, m.w
	}
	return m.w, m.h
}

// Render devuelve el rectángulo crop (en la imagen enderezada, y recortado a ella) reducido a w×h; nunca amplía más allá de
// repetir píxeles. Con white, lo transparente queda sobre blanco.
func (m *Image) Render(crop image.Rectangle, w, h int, white bool) *image.RGBA {
	ow, oh := m.Size()
	crop = crop.Intersect(image.Rect(0, 0, ow, oh))
	if crop.Empty() {
		crop = image.Rect(0, 0, ow, oh)
	}
	w, h = max(w, 1), max(h, 1)
	b := m.src.Bounds()
	x0, y0 := unorient(m.o, crop.Min.X, crop.Min.Y, m.w, m.h)
	x1, y1 := unorient(m.o, crop.Max.X-1, crop.Max.Y-1, m.w, m.h)
	r := image.Rect(min(x0, x1), min(y0, y1), max(x0, x1)+1, max(y0, y1)+1)
	// De la imagen subida a la que hay en memoria: hacia fuera, para que no quede vacío.
	if sw, sh := b.Dx(), b.Dy(); sw != m.w || sh != m.h {
		r = image.Rect(r.Min.X*sw/m.w, r.Min.Y*sh/m.h, (r.Max.X*sw+m.w-1)/m.w, (r.Max.Y*sh+m.h-1)/m.h)
	}
	r = r.Add(b.Min)
	if m.o >= 5 {
		w, h = h, w
	}
	return orient(reduce(m.src, r, w, h, white), m.o)
}

// Reduce devuelve src entero reducido a w×h.
func Reduce(src *image.RGBA, w, h int) *image.RGBA { return reduce(src, src.Bounds(), w, h, false) }

// reduce pinta el rectángulo r de src en una imagen de w×h promediando el área que cubre cada píxel. Solo guarda una fila de
// sumas: no hay búferes del tamaño del origen.
func reduce(src image.RGBA64Image, r image.Rectangle, w, h int, white bool) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	sw, sh := r.Dx(), r.Dy()
	// En unidades de 1/w (y de 1/h): el píxel de origen sx cubre [sx*w, (sx+1)*w) y el de destino x cubre [x*sw, (x+1)*sw).
	total := uint64(sw) * uint64(sh)
	sum := make([][4]uint64, w)
	for y := range h {
		clear(sum)
		top, bottom := y*sh, (y+1)*sh
		for sy := top / h; sy*h < bottom; sy++ {
			wy := uint64(min((sy+1)*h, bottom) - max(sy*h, top))
			for x := range w {
				left, right := x*sw, (x+1)*sw
				var line [4]uint64
				for sx := left / w; sx*w < right; sx++ {
					wx := uint64(min((sx+1)*w, right) - max(sx*w, left))
					c := src.RGBA64At(r.Min.X+sx, r.Min.Y+sy)
					line[0] += wx * uint64(c.R)
					line[1] += wx * uint64(c.G)
					line[2] += wx * uint64(c.B)
					line[3] += wx * uint64(c.A)
				}
				for i := range 4 {
					sum[x][i] += wy * line[i]
				}
			}
		}
		row := dst.Pix[y*dst.Stride:]
		for x := range w {
			var v [4]uint64
			for i := range 4 {
				v[i] = (sum[x][i] + total/2) / total
			}
			if white { // los valores vienen premultiplicados
				rest := 0xffff - v[3]
				v[0], v[1], v[2], v[3] = v[0]+rest, v[1]+rest, v[2]+rest, 0xffff
			}
			for i := range 4 {
				row[4*x+i] = uint8(min(v[i], 0xffff) >> 8)
			}
		}
	}
	return dst
}

// unorient lleva un píxel de la imagen enderezada (orientación EXIF o) a la guardada, de w×h.
func unorient(o, x, y, w, h int) (int, int) {
	switch o {
	case 2:
		return w - 1 - x, y
	case 3:
		return w - 1 - x, h - 1 - y
	case 4:
		return x, h - 1 - y
	case 5:
		return y, x
	case 6:
		return y, h - 1 - x
	case 7:
		return w - 1 - y, h - 1 - x
	case 8:
		return w - 1 - y, x
	}
	return x, y
}

// orient endereza según la orientación EXIF.
func orient(src *image.RGBA, o int) *image.RGBA {
	if o <= 1 || o > 8 {
		return src
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range dh {
		for x := range dw {
			sx, sy := unorient(o, x, y, w, h)
			dst.SetRGBA(x, y, src.RGBAAt(sx, sy))
		}
	}
	return dst
}

// pngCost: los bytes de la imagen decodificada; entrelazada, además una imagen por pasada.
func pngCost(data []byte, cfg image.Config) (int64, error) {
	var bytesPerPixel int64 = 4
	switch cfg.ColorModel {
	case color.Gray16Model, color.RGBA64Model, color.NRGBA64Model:
		return 0, ErrDepth
	case color.GrayModel:
		if !hasChunk(data, "tRNS") { // con transparencia el decodificador arma NRGBA
			bytesPerPixel = 1
		}
	}
	if _, paletted := cfg.ColorModel.(color.Palette); paletted {
		bytesPerPixel = 1
	}
	if data[24] == 16 { // profundidad declarada en IHDR: vale también para gris con alfa
		return 0, ErrDepth
	}
	cost := bytesPerPixel * int64(cfg.Width) * int64(cfg.Height)
	if data[28] != 0 {
		cost *= 2
	}
	return cost, nil
}

// hasChunk busca un bloque de un PNG antes de los datos.
func hasChunk(data []byte, name string) bool {
	for i := 8; i+8 <= len(data); {
		id := string(data[i+4 : i+8])
		if id == name {
			return true
		}
		n := int64(binary.BigEndian.Uint32(data[i:]))
		if id == "IDAT" || n > int64(len(data)-i) {
			break
		}
		i += 12 + int(n)
	}
	return false
}

// jpegCost recorre las marcas como lo hace el decodificador: los planos, los coeficientes si es progresivo (4 bytes por muestra)
// y la copia a RGB si el archivo no va en YCbCr.
func jpegCost(data []byte, cfg image.Config) (int64, error) {
	var comps [][3]byte // identificador, muestreo horizontal y vertical
	progressive, rgb := false, false
	scans := 0
	for i := 2; i+1 < len(data); {
		if data[i] != 0xff { // restos entre marcas y datos comprimidos
			i++
			continue
		}
		marker := data[i+1]
		switch {
		case marker == 0xff:
			i++
			continue
		case marker == 0x00, marker >= 0xd0 && marker <= 0xd7: // lo demás lleva longitud, como lo lee el decodificador
			i += 2
			continue
		case marker == 0xd9:
			i = len(data)
			continue
		}
		if i+4 > len(data) {
			break
		}
		n := int(binary.BigEndian.Uint16(data[i+2:]))
		if n < 2 || i+2+n > len(data) {
			break
		}
		seg := data[i+4 : i+2+n]
		i += 2 + n
		switch marker {
		case 0xda:
			if scans++; scans > maxScans {
				return 0, ErrScans
			}
		case 0xc0, 0xc1, 0xc2:
			if comps != nil || len(seg) < 6 {
				return 0, ErrBroken
			}
			count := int(seg[5])
			if count == 4 {
				return 0, ErrCMYK
			}
			if (count != 1 && count != 3) || len(seg) < 6+3*count {
				return 0, ErrBroken
			}
			if int(binary.BigEndian.Uint16(seg[1:])) != cfg.Height || int(binary.BigEndian.Uint16(seg[3:])) != cfg.Width {
				return 0, ErrBroken
			}
			for k := range count {
				c := seg[6+3*k:]
				comps = append(comps, [3]byte{c[0], c[1] >> 4, c[1] & 0x0f})
			}
			progressive = marker == 0xc2
		case 0xee: // Adobe: transformación 0 es RGB sin convertir
			if len(seg) >= 12 && string(seg[:5]) == "Adobe" && seg[11] == 0 {
				rgb = true
			}
		}
	}
	if comps == nil {
		return 0, ErrBroken
	}
	if len(comps) == 1 {
		comps[0][1], comps[0][2] = 1, 1
	}
	maxH, maxV := 0, 0
	for _, c := range comps {
		if c[1] < 1 || c[1] > 4 || c[2] < 1 || c[2] > 4 {
			return 0, ErrBroken
		}
		maxH, maxV = max(maxH, int(c[1])), max(maxV, int(c[2]))
	}
	mxx, myy := int64((cfg.Width+8*maxH-1)/(8*maxH)), int64((cfg.Height+8*maxV-1)/(8*maxV))
	var samples int64
	for _, c := range comps {
		samples += 64 * mxx * myy * int64(c[1]) * int64(c[2])
	}
	if len(comps) == 3 {
		// Solo los muestreos que Go decodifica en su sitio (4:4:4, 4:4:0, 4:2:2, 4:2:0, 4:1:1, 4:1:0); con los demás arma copias
		// que multiplican la memoria.
		y, cb, cr := comps[0], comps[1], comps[2]
		if cb[1] != cr[1] || cb[2] != cr[2] || int(y[1]) != maxH || int(y[2]) != maxV || maxH%int(cb[1]) != 0 || maxV%int(cb[2]) != 0 {
			return 0, ErrSampling
		}
		switch [2]int{maxH / int(cb[1]), maxV / int(cb[2])} {
		case [2]int{1, 1}, [2]int{1, 2}, [2]int{2, 1}, [2]int{2, 2}, [2]int{4, 1}, [2]int{4, 2}:
		default:
			return 0, ErrSampling
		}
		rgb = rgb || (comps[0][0] == 'R' && comps[1][0] == 'G' && comps[2][0] == 'B')
	}
	cost := samples
	if progressive {
		cost += 4 * samples
	}
	if rgb && len(comps) == 3 {
		cost += 4 * int64(cfg.Width) * int64(cfg.Height)
	}
	return cost, nil
}
