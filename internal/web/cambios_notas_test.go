package web_test

import "testing"

// Una palabra que solo está en las notas largas encuentra el cambio y lo dice.
func TestBuscarCambiosEnLasNotas(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	const p = `(SELECT id FROM projects WHERE slug = 'jig')`
	e.sql(t, `INSERT INTO trunk_index (project_id, tx, parent, kind, agent, motive, task, folder, files, has_notes, landed_at)
		VALUES (`+p+`, 1001, 1000, 'land', 'robot', 'arreglo corto', 't', 'f', 1, true, now())`)
	e.sql(t, `INSERT INTO trunk_index_state (project_id, indexed_tip) VALUES (`+p+`, 1001)`) // sin leer el tronco no se busca
	e.sql(t, `INSERT INTO trunk_notes (project_id, tx, notes) VALUES (`+p+`, 1001, 'El porqué largo habla del murciélago')`)
	expect(t, e.get(t, "/buscar/cambios?q=murcielago"), 200, "arreglo corto", "coincide en las notas")
	b := expect(t, e.get(t, "/buscar/cambios?q=arreglo+corto"), 200, "arreglo corto")
	notContain(t, "en el motivo", b, "coincide en las notas")
}
