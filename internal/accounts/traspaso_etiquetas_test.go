package accounts_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Las etiquetas por ruta que eran de la organización de origen pasan a ser del proyecto, y lo ya puesto apunta a la copia: la
// regla sigue encontrando la suya y no repite la que alguien quitó.
func TestTraspasoLlevaLasEtiquetasPorRuta(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	label := func(name string) uuid.UUID {
		l, err := e.q.CreateLabel(ctx, store.CreateLabelParams{OrgID: e.org.ID, Name: name, Color: "112233"})
		if err != nil {
			t.Fatal(err)
		}
		return l.ID
	}
	puesta, regla := label("Docs"), label("Pagos")
	label("Ajena") // ni regla ni puesta: no viaja
	exec := func(sql string, args ...any) {
		if _, err := e.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO proposal_settings (project_id, label_rules) VALUES ($1, $2)`, e.proj.ID, "# nota = Ajena\n pagos/ =  pagos \r\n")
	exec(`INSERT INTO proposals (project_id, number, title, base_tx, author_kind, author_name) VALUES ($1, 1, 'x', 1, 'user', 'x')`, e.proj.ID)
	exec(`INSERT INTO proposal_auto_labels (project_id, number, label_id) VALUES ($1, 1, $2)`, e.proj.ID, puesta)

	otra := e.otraOrgConRol(t, authz.RoleMaintainer)
	p, err := e.svc.TransferProject(ctx, e.caller(e.owner), e.proj, otra, "web")
	if err != nil {
		t.Fatal(err)
	}
	var auto, propias string
	if err := e.pool.QueryRow(ctx, `SELECT COALESCE(string_agg(l.name, ',' ORDER BY l.name), '') FROM proposal_auto_labels a
		JOIN labels l ON l.id = a.label_id AND l.project_id = a.project_id WHERE a.project_id = $1`, p.ID).Scan(&auto); err != nil {
		t.Fatal(err)
	}
	if err := e.pool.QueryRow(ctx, `SELECT COALESCE(string_agg(name, ',' ORDER BY name), '') FROM labels WHERE project_id = $1`, p.ID).Scan(&propias); err != nil {
		t.Fatal(err)
	}
	if auto != "Docs" || propias != "Docs,Pagos" {
		t.Fatalf("puestas %q, del proyecto %q (la de la regla era %s)", auto, propias, regla)
	}
}
