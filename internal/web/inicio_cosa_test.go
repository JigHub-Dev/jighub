package web

import (
	"context"
	"testing"

	"jighub/internal/esperapormi"
)

// Lo que no cabe en la fila (rechazar pide motivo; un tope, dos números) se ofrece como enlace junto a lo que sí.
func TestInicioCosaEnlazaLoQueNoCabeEnLaFila(t *testing.T) {
	form := func(needs ...string) *esperapormi.Form { return &esperapormi.Form{Action: "/x", Needs: needs} }
	got := inicioCosa(context.Background(), esperapormi.Thing{Path: "/o/p/aprobaciones", Answers: []esperapormi.Answer{
		{ID: "aprobar", Form: form()}, {ID: "rechazar", Form: form("motivo")}, {ID: "cambiar_tope", Form: form("tokens", "minutos")}}})
	if len(got.Respuestas) != 3 || got.Respuestas[0].Action != "/x" {
		t.Fatalf("respuestas: %+v", got.Respuestas)
	}
	// El tope lleva además a su formulario.
	for i, href := range []string{"/o/p/aprobaciones", "/o/p/aprobaciones#tope"} {
		if x := got.Respuestas[1+i]; x.Action != "" || x.Href != href {
			t.Errorf("no es un enlace a la cosa: %+v", x)
		}
	}
	// Solo con lo que no cabe, un único enlace.
	got = inicioCosa(context.Background(), esperapormi.Thing{Path: "/o/p/aprobaciones", Answers: []esperapormi.Answer{{ID: "rechazar", Form: form("motivo")}}})
	if len(got.Respuestas) != 1 || got.Respuestas[0].Action != "" {
		t.Fatalf("solo rechazar: %+v", got.Respuestas)
	}
}
