package gallery

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"

	"jighub/internal/imaging"
)

const (
	// MaxLogoBytes es lo más que pesa el logo que se sube y el que se guarda.
	MaxLogoBytes = 64 << 10
	// maxLogoPixels y maxLogoSide se comprueban antes de decodificar.
	maxLogoPixels, maxLogoSide = 4_000_000, 4096
	// LogoMIME es el tipo de todo logo guardado.
	LogoMIME = "image/png"
)

// Fallos de PrepareLogo, además de los de imaging.
const (
	ErrLogoTooBig = UploadError("El logo pesa más de 64 KB: usa una imagen más pequeña.")
	ErrLogoFormat = UploadError("Usa JPG, PNG, WebP o GIF para el logo.")
	ErrLogoPixels = UploadError("El logo es demasiado grande (más de 4 megapíxeles o de 4096 píxeles de lado). Redúcelo y vuelve a subirlo.")
)

// PrepareLogo comprueba por su contenido el logo subido y lo recodifica a un PNG de 256 píxeles de lado como mucho: se sirve
// público, así que no puede llevar metadatos (ubicación, cámara) ni nada escondido tras los primeros bytes.
func PrepareLogo(ctx context.Context, data []byte) ([]byte, error) {
	if len(data) > MaxLogoBytes {
		return nil, ErrLogoTooBig
	}
	img, err := imaging.Open(ctx, data, imaging.Limits{MaxSide: maxLogoSide, MaxPixels: maxLogoPixels, Output: 256 * 256, WebPGIF: true})
	switch {
	case errors.Is(err, imaging.ErrFormat):
		return nil, ErrLogoFormat
	case errors.Is(err, imaging.ErrPixels):
		return nil, ErrLogoPixels
	case err != nil:
		return nil, err
	}
	defer img.Close()
	bw, bh := img.Size()
	// Un PNG con mucho detalle puede pesar más que lo que se subió: se reduce hasta que quepa.
	for _, side := range []int{256, 128, 64} {
		w, h := bw, bh
		if long := max(w, h); long > side {
			w, h = max(w*side/long, 1), max(h*side/long, 1)
		}
		var out bytes.Buffer
		if err := png.Encode(&out, img.Render(image.Rect(0, 0, bw, bh), w, h, false)); err != nil {
			return nil, ErrBroken
		}
		if out.Len() <= MaxLogoBytes {
			return out.Bytes(), nil
		}
	}
	return nil, ErrLogoTooBig
}
