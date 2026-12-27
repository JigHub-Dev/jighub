package vcodigo

import (
	"context"
	"jighub/internal/historiaprueba"
	"jighub/internal/jigd"
	"jighub/internal/textos"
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
	// OwnerUnread: no se pudo leer quién lo lleva.
	OwnerUnread bool
	Repairs     []jigd.RepairNotice
}

// testHref es la historia de una prueba. El nombre va en la consulta porque puede llevar «/» y espacios.
func TestHref(base, name string) string {
	return base + "/verificacion/prueba?nombre=" + url.QueryEscape(name)
}

// testStatus dice en una etiqueta y una frase cómo está la prueba.
func testStatus(ctx context.Context, status string) (kind, label, detail string) {
	switch status {
	case historiaprueba.Falla:
		return "peligro", textos.EntregaDTestFailsNow.T(ctx), textos.EntregaDTestFailsNowDetail.T(ctx)
	case historiaprueba.EnRacha:
		return "aviso", textos.EntregaDTestInStreak.T(ctx), textos.EntregaDTestInStreakDetail.T(ctx)
	case historiaprueba.SinRojo:
		return "neutro", textos.EntregaDTestNotRed.T(ctx), textos.EntregaDTestNotRedDetail.T(ctx)
	}
	return "neutro", textos.EntregaDTestNoData.T(ctx), textos.EntregaDTestNoDataDetail.T(ctx)
}
