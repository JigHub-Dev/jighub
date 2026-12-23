package vcodigo

import (
	"jighub/internal/historiaprueba"
	"jighub/internal/web/vistas/vbase"
	"net/url"
)

// PathFailuresVM es el dato de la pantalla de roturas por ruta.
type PathFailuresVM struct {
	vbase.Page
	Ruta string
	// Ready: el índice de rutas llega hasta los cambios que hay que mirar.
	Ready      bool
	Attributed int
	Pruebas    []historiaprueba.PruebaRota
	Cambios    []historiaprueba.Atribucion
}

// pathFailuresHref es la pantalla de un archivo o carpeta.
func pathFailuresHref(base, ruta string) string {
	return base + "/verificacion/ruta?ruta=" + url.QueryEscape(ruta)
}
