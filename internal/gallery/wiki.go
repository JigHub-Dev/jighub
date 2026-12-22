package gallery

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"

	"jighub/internal/imaging"
)

// maxPictureW y maxPictureH son el tamaño máximo de una imagen de la wiki; la proporción no cambia.
const maxPictureW, maxPictureH = 1600, 4000

// Picture es una imagen de la wiki lista para guardar.
type Picture struct {
	Data []byte
	MIME string // image/png o image/jpeg
}

// PreparePicture comprueba por su contenido la imagen subida y la recodifica: PNG para lo que venía en PNG o GIF (capturas y
// diagramas, con su transparencia), JPEG para el resto. Como en las portadas, no queda ningún metadato ni nada escondido.
func PreparePicture(ctx context.Context, data []byte) (Picture, error) {
	if len(data) == 0 {
		return Picture{}, ErrEmpty
	}
	if len(data) > MaxUploadBytes {
		return Picture{}, ErrTooBig
	}
	img, err := imaging.Open(ctx, data, imaging.Limits{MaxSide: maxSide, MaxPixels: maxPixels, Output: maxPictureW * maxPictureH, WebPGIF: true})
	switch {
	case errors.Is(err, imaging.ErrFormat):
		return Picture{}, ErrFormat
	case errors.Is(err, imaging.ErrPixels):
		return Picture{}, ErrPixels
	case err != nil:
		return Picture{}, err
	}
	defer img.Close()
	w, h := img.Size()
	nw, nh := w, h
	if nw > maxPictureW {
		nw, nh = maxPictureW, max(h*maxPictureW/w, 1)
	}
	if nh > maxPictureH {
		nw, nh = max(nw*maxPictureH/nh, 1), maxPictureH
	}
	var out bytes.Buffer
	if t := http.DetectContentType(data); t == "image/png" || t == "image/gif" {
		if err := png.Encode(&out, img.Render(image.Rect(0, 0, w, h), nw, nh, false)); err != nil {
			return Picture{}, ErrBroken
		}
		if out.Len() <= MaxUploadBytes {
			return Picture{Data: out.Bytes(), MIME: "image/png"}, nil
		}
		out.Reset() // una foto guardada como PNG: en JPEG cabe
	}
	if err := jpeg.Encode(&out, img.Render(image.Rect(0, 0, w, h), nw, nh, true), &jpeg.Options{Quality: 85}); err != nil {
		return Picture{}, ErrBroken
	}
	return Picture{Data: out.Bytes(), MIME: "image/jpeg"}, nil
}
