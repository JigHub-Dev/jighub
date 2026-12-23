package codesearch

import (
	"reflect"
	"testing"
)

// Cada filtro de la caja, solo, se lee como filtro y no como texto a buscar.
func TestParseDiscussionQueryCadaFiltroSolo(t *testing.T) {
	for _, raw := range []string{
		"autor:ana", "-autor:ana", "etiqueta:bug", "-etiqueta:bug", "sin:etiqueta", "categoria:ideas", "-categoria:ideas", "tipo:pregunta",
		"is:abierta", "is:cerrada", "is:respondida", "is:sin-responder", "respuesta:agente", "respuesta:persona", "motivo:resuelta",
		"motivo:desactualizada", "motivo:duplicada", "is:agente", "is:persona", "is:humano", "comenta:ana", "creado:>2026-01-01",
		"actualizado:>2026-01-01", "org:acme", "proyecto:web", "orden:actividad", "orden:recientes", "orden:antiguos",
		"orden:comentados", "orden:votos",
	} {
		f, err := ParseDiscussionQuery(raw)
		if err != nil || !f.Qualified || f.Text != "" || reflect.DeepEqual(f, DiscussionFilter{Qualified: true}) {
			t.Errorf("%q: %+v %v", raw, f, err)
		}
	}
	for raw, want := range map[string]string{"is:persona": "user", "is:humano": "user", "is:agente": "agent", "is:persona despliegue": "user"} {
		if f, err := ParseDiscussionQuery(raw); err != nil || f.AuthorKind != want || !f.Qualified {
			t.Errorf("%q: %+v %v", raw, f, err)
		}
	}
}
