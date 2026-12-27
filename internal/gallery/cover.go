package gallery

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/jpeg"

	"jighub/internal/idioma"
	"jighub/internal/imaging"
	"jighub/internal/textos"
)

const (
	// MaxUploadBytes es lo más que puede pesar la imagen que se sube.
	MaxUploadBytes = 4 << 20
	// maxPixels y maxSide se comprueban antes de decodificar: un archivo pequeño puede declarar una imagen enorme.
	maxPixels = 20_000_000
	maxSide   = 16384
	// maxCoverW y maxCoverH son el tamaño máximo de lo que se guarda; la proporción no cambia.
	maxCoverW, maxCoverH = 1280, 2560
	// CoverMIME es el tipo de toda portada guardada.
	CoverMIME = "image/jpeg"
)

// UploadError es un fallo de la imagen subida, con el texto que ve la persona.
type UploadError = imaging.Error

// Fallos de imaging que PrepareCover deja pasar.
const (
	ErrBroken = imaging.ErrBroken
	ErrDepth  = imaging.ErrDepth
)

// Fallos de PrepareCover, además de los de imaging. Error() da el español; la web los enseña con Mensaje.
var (
	ErrEmpty  = UploadError(textos.ProyectoBaseAImgElige.En(idioma.ES))
	ErrTooBig = UploadError(textos.ProyectoBaseAImgPesa.En(idioma.ES))
	ErrFormat = UploadError(textos.ProyectoBaseAImgFormato.En(idioma.ES))
	ErrPixels = UploadError(textos.ProyectoBaseAImgPixeles.En(idioma.ES))
)

// Mensaje es lo que se enseña de un fallo de imagen en el idioma de ctx.
func Mensaje(ctx context.Context, err error) string {
	var bad UploadError
	if errors.As(err, &bad) {
		for _, x := range []struct {
			err UploadError
			t   idioma.Texto
		}{
			{ErrEmpty, textos.ProyectoBaseAImgElige}, {ErrTooBig, textos.ProyectoBaseAImgPesa},
			{ErrFormat, textos.ProyectoBaseAImgFormato}, {ErrPixels, textos.ProyectoBaseAImgPixeles},
			{ErrLogoTooBig, textos.ProyectoBaseAImgLogoPesa}, {ErrLogoFormat, textos.ProyectoBaseAImgLogoFormato},
			{ErrLogoPixels, textos.ProyectoBaseAImgLogoPixeles},
		} {
			if bad == x.err {
				return x.t.T(ctx)
			}
		}
	}
	return idioma.Mensaje(ctx, err)
}

// Cover es una portada lista para guardar.
type Cover struct {
	Data    []byte // JPEG
	Version string // cambia con el contenido; va en la dirección y en el ETag
}

// PrepareCover comprueba por su contenido la imagen subida y la recodifica a un JPEG de 1280 píxeles de ancho como mucho,
// con lo transparente sobre blanco. Así no queda ningún metadato (ubicación, cámara) ni nada escondido en el archivo. La
// orientación que anotaba la cámara se aplica antes.
func PrepareCover(ctx context.Context, data []byte) (Cover, error) {
	if len(data) == 0 {
		return Cover{}, ErrEmpty
	}
	if len(data) > MaxUploadBytes {
		return Cover{}, ErrTooBig
	}
	img, err := imaging.Open(ctx, data, imaging.Limits{MaxSide: maxSide, MaxPixels: maxPixels, Output: maxCoverW * maxCoverH, WebPGIF: true})
	switch {
	case errors.Is(err, imaging.ErrFormat):
		return Cover{}, ErrFormat
	case errors.Is(err, imaging.ErrPixels):
		return Cover{}, ErrPixels
	case err != nil:
		return Cover{}, err
	}
	defer img.Close()
	w, h := img.Size()
	nw, nh := w, h
	if nw > maxCoverW {
		nw, nh = maxCoverW, max(h*maxCoverW/w, 1)
	}
	if nh > maxCoverH {
		nw, nh = max(nw*maxCoverH/nh, 1), maxCoverH
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img.Render(image.Rect(0, 0, w, h), nw, nh, true), &jpeg.Options{Quality: 85}); err != nil {
		return Cover{}, ErrBroken
	}
	sum := sha256.Sum256(out.Bytes())
	return Cover{Data: out.Bytes(), Version: hex.EncodeToString(sum[:8])}, nil
}
