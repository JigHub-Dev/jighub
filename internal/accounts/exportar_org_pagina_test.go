package accounts_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// La descarga de la organización lleva lo de su página: diseño propio, respuestas compartidas y las categorías de sus discusiones.
func TestExportarOrganizacionLlevaSuPagina(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO org_designs (org_id, draft) VALUES ($1, '{"marca":"diseno-propio"}')`, []any{e.org.ID}},
		{`INSERT INTO shared_replies (org_id, title, body) VALUES ($1, 'gracias', 'respuesta-de-la-organizacion')`, []any{e.org.ID}},
		{`INSERT INTO discussion_categories (project_id, slug, name) VALUES ($1, 'propias', 'categoria-propia')`, []any{e.proj.ID}},
		{`INSERT INTO org_discussions (org_id, project_id) VALUES ($1, $2)`, []any{e.org.ID, e.proj.ID}},
	} {
		if _, err := e.pool.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	data, err := e.svc.ExportOrg(ctx, e.caller(e.owner), e.org, "", "diseno_de_la_pagina", "respuestas_compartidas", "categorias_de_discusion")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"diseno-propio", "respuesta-de-la-organizacion", "categoria-propia"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("falta %s en %s", want, raw)
		}
	}
}
