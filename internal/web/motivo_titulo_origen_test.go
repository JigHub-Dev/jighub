package web_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/rls"
	"jighub/internal/web/vistas/vbase"
)

// Lo que un derivado copió de su original dice de qué propuesta y de qué proyecto viene solo mientras el original se vea; si
// deja de verse, ni nombre ni enlace.
func TestElCambioUnidoNoNombraUnOriginalQueNoSeVe(t *testing.T) {
	e := newDeriveEnv(t)
	fork := e.forked(t, "2")
	ana := e.addUser(t, "ana", "", false)
	e.sql(t, `INSERT INTO proposals (id, project_id, number, title, state, base_tx, author_kind, author_id, author_name)
		VALUES ($1, $2, 1, 'Saludo', 'merged', 0, 'user', $3, 'ana')`, uuid.New(), e.origin.ID, ana.ID)
	e.sql(t, "INSERT INTO change_marks (project_id, proposal, token) VALUES ($1, 1, '0123456789ab')", e.origin.ID)
	const motive = "Unir [jh-0123456789ab] (propuesta #1 de @ana, unida por @beto)"
	ctx := rls.Maintenance(context.Background(), "prueba: títulos")

	title, de := e.srv.TituloListadoForTest(ctx, fork.ID, motive)
	if title != "Saludo" || de.Propia || de.De != "equipo/jig" || de.Href("/acme/jig-bea") != "/equipo/jig/propuestas/1" {
		t.Errorf("de un original público: %q %+v", title, de)
	}
	title, de = e.srv.TituloListadoForTest(ctx, e.origin.ID, motive)
	if title != "Saludo" || !de.Propia || de.De != "" || de.Href("/equipo/jig") != "/equipo/jig/propuestas/1" {
		t.Errorf("en el propio proyecto: %q %+v", title, de)
	}
	e.visibility(t, e.origin, "private")
	title, de = e.srv.TituloListadoForTest(ctx, fork.ID, motive)
	if title != motive || de != (vbase.DeLaPropuesta{}) {
		t.Errorf("de un original que ya no se ve: %q %+v", title, de)
	}
}
