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

// SocialCard compone la tarjeta social (PNG de card.W × card.H) con la imagen subida o la portada del README: entera,
// centrada y reducida hasta caber; una pequeña no se amplía. Lo que no cubre va del color de sus bordes, para que una portada
// oscura no salga entre franjas claras. data pasa por imaging como cualquier otra imagen.
func SocialCard(ctx context.Context, data []byte) ([]byte, error) {
	img, err := imaging.Open(ctx, data, imaging.Limits{MaxSide: maxSide, MaxPixels: maxPixels, Output: card.W * card.H, WebPGIF: true})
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
	pic := img.Render(image.Rect(0, 0, w, h), nw, nh, false) // lo transparente (esquinas redondeadas) toma el relleno
	b := pic.Bounds()
	// Dos mitades: arriba y abajo con el color de la primera y la última fila; si solo sobra a los lados, izquierda y derecha.
	first, second := image.Rect(0, 0, card.W, card.H/2), image.Rect(0, card.H/2, card.W, card.H)
	a, z := image.Rect(b.Min.X, b.Min.Y, b.Max.X, b.Min.Y+1), image.Rect(b.Min.X, b.Max.Y-1, b.Max.X, b.Max.Y)
	if nh == card.H {
		first, second = image.Rect(0, 0, card.W/2, card.H), image.Rect(card.W/2, 0, card.W, card.H)
		a, z = image.Rect(b.Min.X, b.Min.Y, b.Min.X+1, b.Max.Y), image.Rect(b.Max.X-1, b.Min.Y, b.Max.X, b.Max.Y)
	}
	draw.Draw(canvas, first, image.NewUniform(edgeColor(pic, a)), image.Point{}, draw.Src)
	draw.Draw(canvas, second, image.NewUniform(edgeColor(pic, z)), image.Point{}, draw.Src)
	at := image.Pt((card.W-nw)/2, (card.H-nh)/2)
	draw.Draw(canvas, image.Rectangle{Min: at, Max: at.Add(image.Pt(nw, nh))}, pic, b.Min, draw.Over)
	var out bytes.Buffer
	if err := png.Encode(&out, canvas); err != nil {
		return nil, ErrBroken
	}
	return out.Bytes(), nil
}

// edgeColor es el color de una franja de un píxel: la mediana de cada canal de lo opaco, que no se deja llevar por un detalle
// suelto. Sin nada opaco, blanco.
func edgeColor(img image.Image, r image.Rectangle) color.RGBA {
	var seen [3][256]int
	n := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			cr, cg, cb, ca := img.At(x, y).RGBA()
			if ca != 0xFFFF {
				continue
			}
			seen[0][cr>>8]++
			seen[1][cg>>8]++
			seen[2][cb>>8]++
			n++
		}
	}
	if n == 0 {
		return color.RGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF}
	}
	var mid [3]uint8
	for i := range seen {
		for v, total := 0, 0; v < 256; v++ {
			if total += seen[i][v]; total*2 >= n {
				mid[i] = uint8(v)
				break
			}
		}
	}
	return color.RGBA{R: mid[0], G: mid[1], B: mid[2], A: 0xFF}
}
