package gallery

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"

	"jighub/internal/card"
	"jighub/internal/imaging"
)

// socialFondo rellena lo que la imagen no cubre: el gris del lienzo de la tarjeta generada (internal/card).
var socialFondo = color.RGBA{R: 0xF3, G: 0xF4, B: 0xF6, A: 0xFF}

// SocialCard compone la tarjeta social (PNG de card.W × card.H) con la imagen que subieron: entera, centrada y reducida hasta
// caber; una pequeña no se amplía. data es lo guardado en project_covers, y pasa por imaging como cualquier otra imagen.
func SocialCard(ctx context.Context, data []byte) ([]byte, error) {
	img, err := imaging.Open(ctx, data, imaging.Limits{MaxSide: maxSide, MaxPixels: maxPixels, Output: card.W * card.H})
	switch {
	case errors.Is(err, imaging.ErrFormat):
		return nil, ErrFormat
	case errors.Is(err, imaging.ErrPixels):
		return nil, ErrPixels
	case err != nil:
		return nil, err
	}
	defer img.Close()
	w, h := img.Size()
	nw, nh := w, h
	if nw > card.W {
		nw, nh = card.W, max(h*card.W/w, 1)
	}
	if nh > card.H {
		nw, nh = max(nw*card.H/nh, 1), card.H
	}
	canvas := image.NewRGBA(image.Rect(0, 0, card.W, card.H))
	draw.Draw(canvas, canvas.Bounds(), image.NewUniform(socialFondo), image.Point{}, draw.Src)
	at := image.Pt((card.W-nw)/2, (card.H-nh)/2)
	draw.Draw(canvas, image.Rectangle{Min: at, Max: at.Add(image.Pt(nw, nh))}, img.Render(image.Rect(0, 0, w, h), nw, nh, true), image.Point{}, draw.Src)
	var out bytes.Buffer
	if err := png.Encode(&out, canvas); err != nil {
		return nil, ErrBroken
	}
	return out.Bytes(), nil
}
