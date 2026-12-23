package web

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/review"
	"jighub/internal/web/vistas/vbase"
)

// La copia de una revisión no se repite al lado de ella, salvo la de un reparo cerrado en jig que aquí sigue abierto.
func TestNotasDeJigSinLasCopias(t *testing.T) {
	notes := parseJigNotes([]json.RawMessage{
		json.RawMessage(`{"id":"N1","kind":"review-ok","agent":"ana","text":"bien","closed_by":null}`),
		json.RawMessage(`{"id":"N2","kind":"review-concern","agent":"ana","text":"ojo","closed_by":"bea"}`),
		json.RawMessage(`{"id":"N3","kind":"review-concern","agent":"ana","text":"resuelto aquí, ficha vieja","closed_by":null}`),
		json.RawMessage(`{"id":"N4","kind":"info","agent":"bea","text":"desde la carpeta","closed_by":null}`),
	})
	got := otherJigNotes(notes, []review.Item{
		{JigNoteID: "N1", State: "ok"},
		{JigNoteID: "N2", State: "concern", Open: true},
		{JigNoteID: "N3", State: "concern"},
		{State: "ok"},
	})
	if len(got) != 2 || got[0].ID != "N2" || !got[0].Resolved || got[1].ID != "N4" {
		t.Errorf("notas: %+v", got)
	}

	// Tras reenlazar con jig no hay ids: la nota de una revisión se reconoce por su enlace y por quién la firma.
	id := uuid.New()
	text := "Visto bueno: https://hub.test/equipo/jig/cambio/3/revision#rev-" + id.String()
	old := []vbase.JigNote{{ID: "N5", By: "ana", Text: text}, {ID: "N6", By: "bea", Text: text}}
	if got = otherJigNotes(old, []review.Item{{ID: id, Reviewer: "ana", State: "ok"}}); len(got) != 1 || got[0].ID != "N6" {
		t.Errorf("nota vieja repetida: %+v", got)
	}
}
