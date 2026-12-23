package terminal

import "testing"

func TestComentarioPublicadoDiceLosIds(t *testing.T) {
	var nuevo, enCambio publicado
	nuevo.ID = "c1"
	enCambio.ID = "h1"
	enCambio.Comments = append(enCambio.Comments, struct {
		ID string `json:"id"`
	}{"h1"}, struct {
		ID string `json:"id"`
	}{"c9"})
	for got, want := range map[string]string{
		nuevo.dicho(""):                 "Comentario publicado (comentario c1, hilo c1).",
		nuevo.dicho("h0"):               "Comentario publicado (comentario c1, hilo h0).",
		enCambio.dicho("h1"):            "Comentario publicado (comentario c9, hilo h1).",
		(publicado{}).dicho(""):         "Comentario publicado.",
		(publicado{ID: "h"}).dicho("h"): "Comentario publicado (hilo h).",
	} {
		if got != want {
			t.Errorf("dicho = %q, se esperaba %q", got, want)
		}
	}
}
