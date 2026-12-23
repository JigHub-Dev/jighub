package web_test

import (
	"net/http"
	"testing"
)

// La descarga trae las propuestas de la búsqueda, con sesión; sin ella manda a entrar.
func TestPropuestasEnCSV(t *testing.T) {
	e := exportEnv(t)
	ana := mustUser(t, e, "ana")
	e.sql(t, `INSERT INTO proposals (project_id, number, title, base_tx, author_kind, author_id, author_name)
		SELECT id, 1, '=formula en el titulo', 1, 'user', $1, 'ana' FROM projects WHERE slug = 'jig'`, ana.ID)
	// La búsqueda junta cada propuesta con su versión actual, que el programa crea siempre con ella.
	e.sql(t, `INSERT INTO proposal_revisions (proposal_id, rev, base_tx, by_name) SELECT id, rev, base_tx, author_name FROM proposals WHERE number = 1`)
	const path = "/equipo/jig/propuestas/csv"
	expect(t, e.get(t, path), http.StatusOK, "numero,titulo,estado", "'=formula en el titulo", "abierta", "/equipo/jig/propuestas/1")
}
