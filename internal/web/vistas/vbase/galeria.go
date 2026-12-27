package vbase

import (
	"context"
	"jighub/internal/community"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"strconv"
)

// galleryAll abre la galería entera donde «/» es la portada.
const GalleryAll = "/?orden=movimiento"

// starsShort abrevia las estrellas de una tarjeta: 812, 1,8 mil.
func starsShort(ctx context.Context, n int) string {
	if n < 1000 {
		return strconv.Itoa(n)
	}
	d := (n + 50) / 100
	if d%10 == 0 || d >= 100 {
		return textos.ComunidadGenteEstrellasMil.T(ctx, strconv.Itoa((n+500)/1000))
	}
	sep := "."
	if idioma.Actual(ctx) == idioma.ES {
		sep = ","
	}
	return textos.ComunidadGenteEstrellasMil.T(ctx, strconv.Itoa(d/10)+sep+strconv.Itoa(d%10))
}

// weekWhy dice en una frase por qué un proyecto sale en «Esta semana».
func weekWhy(ctx context.Context, w community.Week) string {
	out := textos.ComunidadGenteCambiosEnVerde.T(ctx)
	if w.People > 0 {
		out = textos.ComunidadGenteCuantasPersonas.T(ctx, w.People)
	}
	if w.Reviewed {
		out += textos.ComunidadGenteRevisadoPorOtro.T(ctx)
	}
	return out
}
