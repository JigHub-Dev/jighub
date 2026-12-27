// Package avatar convierte la imagen que sube una persona en su foto de perfil: comprueba por contenido qué es, la recorta a un
// cuadrado, la reduce y la vuelve a codificar. Del archivo original no sale nada: ni metadatos (dónde se tomó, con qué teléfono)
// ni bytes que no sean píxeles.
package avatar

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"image"
	"image/jpeg"
	"image/png"

	"jighub/internal/idioma"
	"jighub/internal/imaging"
	"jighub/internal/textos"
)

const (
	MaxBytes  = 5 << 20    // tope del archivo subido
	MaxSide   = 8000       // tope de cada lado, en píxeles
	MaxPixels = 30_000_000 // tope de píxeles: lo que se decodifica ocupa 4 bytes por cada uno
	Large     = 400
	Small     = 80
)

var (
	ErrSize   = idioma.NuevoError(textos.ComunidadDominioFotoPesa)
	ErrType   = idioma.NuevoError(textos.ComunidadDominioFotoTipo)
	ErrPixels = idioma.NuevoError(textos.ComunidadDominioFotoPixeles)
	ErrBroken = idioma.NuevoError(textos.ComunidadDominioFotoRota)
)

// Crop es el cuadrado elegido, en píxeles de la imagen ya enderezada. Con Size 0 (o fuera de la imagen) se toma el centro.
type Crop struct{ X, Y, Size int }

// Photo es la foto ya codificada en sus dos tamaños.
type Photo struct {
	Large, Small []byte
	ContentType  string
	Hash         string
}

// Process valida y recodifica data. Los errores son mensajes para quien la subió, salvo los de imaging.Open sobre el turno, la
// memoria y el contexto.
func Process(ctx context.Context, data []byte, c Crop) (Photo, error) {
	if len(data) > MaxBytes {
		return Photo{}, ErrSize
	}
	img, err := imaging.Open(ctx, data, imaging.Limits{MaxSide: MaxSide, MaxPixels: MaxPixels, Output: Large * Large, WebPGIF: true})
	switch {
	case errors.Is(err, imaging.ErrFormat):
		return Photo{}, ErrType
	case errors.Is(err, imaging.ErrPixels):
		return Photo{}, ErrPixels
	case errors.Is(err, imaging.ErrBroken):
		return Photo{}, ErrBroken
	case err != nil:
		return Photo{}, err
	}
	defer img.Close()
	ow, oh := img.Size()
	sq := square(c, ow, oh)
	side := min(Large, sq.Dx())
	large := img.Render(sq, side, side, false)
	small := min(Small, side)

	p := Photo{ContentType: "image/png"}
	opaque := large.Opaque()
	if opaque {
		p.ContentType = "image/jpeg"
	}
	if p.Large, err = encode(large, opaque); err != nil {
		return Photo{}, err
	}
	if p.Small, err = encode(imaging.Reduce(large, small, small), opaque); err != nil {
		return Photo{}, err
	}
	// La dirección es al azar, no sale de la imagen: con la misma foto en la mano no se averigua si alguien la usa.
	var id [16]byte
	rand.Read(id[:])
	p.Hash = hex.EncodeToString(id[:])
	return p, nil
}

func square(c Crop, w, h int) image.Rectangle {
	// Se compara restando: sumar lo que llega del formulario desborda y deja pasar un cuadrado imposible.
	if c.Size > 0 && c.Size <= min(w, h) && c.X >= 0 && c.X <= w-c.Size && c.Y >= 0 && c.Y <= h-c.Size {
		return image.Rect(c.X, c.Y, c.X+c.Size, c.Y+c.Size)
	}
	s := min(w, h)
	x, y := (w-s)/2, (h-s)/2
	return image.Rect(x, y, x+s, y+s)
}

func encode(img *image.RGBA, opaque bool) ([]byte, error) {
	var b bytes.Buffer
	var err error
	if opaque {
		err = jpeg.Encode(&b, img, &jpeg.Options{Quality: 85})
	} else {
		err = png.Encode(&b, img)
	}
	return b.Bytes(), err
}
