package vbase

import (
	"jighub/internal/community"
	"strconv"
)

// galleryAll abre la galería entera donde «/» es la portada.
const GalleryAll = "/?orden=movimiento"

// starsShort abrevia las estrellas de una tarjeta: 812, 1,8 mil.
func starsShort(n int) string {
	if n < 1000 {
		return strconv.Itoa(n)
	}
	d := (n + 50) / 100
	if d%10 == 0 || d >= 100 {
		return strconv.Itoa((n+500)/1000) + " mil"
	}
	return strconv.Itoa(d/10) + "," + strconv.Itoa(d%10) + " mil"
}

// weekWhy dice en una frase por qué un proyecto sale en «Esta semana».
func weekWhy(w community.Week) string {
	out := "Cambios en verde"
	if w.People > 0 {
		out = Plural(w.People, "persona", "personas")
	}
	if w.Reviewed {
		out += ", revisado por alguien más"
	}
	return out
}
