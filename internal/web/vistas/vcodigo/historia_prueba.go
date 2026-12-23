package vcodigo

import (
	"jighub/internal/historiaprueba"
	"jighub/internal/jigd"
	"jighub/internal/web/vistas/vbase"
	"net/url"
)

// TestHistoryVM es el dato de la pantalla de una prueba.
type TestHistoryVM struct {
	vbase.Page
	H historiaprueba.Historia
	// OwnerName: quién tomó el incidente abierto que la nombra.
	OwnerName string
	CanClaim  bool
	Repairs   []jigd.RepairNotice
}

// testHref es la historia de una prueba. El nombre va en la consulta porque puede llevar «/» y espacios.
func TestHref(base, name string) string {
	return base + "/verificacion/prueba?nombre=" + url.QueryEscape(name)
}

// testStatus dice en una etiqueta y una frase cómo está la prueba.
func testStatus(status string) (kind, label, detail string) {
	switch status {
	case historiaprueba.Falla:
		return "peligro", "falla ahora", "Hay algo abierto que la nombra, o la corrida más nueva la vio fallar."
	case historiaprueba.EnRacha:
		return "aviso", "falló desde el último verde", "La corrida más nueva no la nombra."
	case historiaprueba.SinRojo:
		return "neutro", "nada rojo la nombra", "jig la recuerda de antes."
	}
	return "neutro", "sin datos", "Nada de lo que jig guarda la nombra. No quiere decir que no haya fallado nunca."
}
