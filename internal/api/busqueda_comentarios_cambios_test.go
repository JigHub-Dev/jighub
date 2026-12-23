package api_test

import (
	"net/url"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
)

// GET /api/v1/search/change-comments: lo dicho al revisar un @N, solo de lo que el token puede leer y sin lo borrado.
func TestBuscarEnLaConversacionDeLosCambios(t *testing.T) {
	f := setup(t)
	f.a.SetTools(api.Tools{SearchDB: f.pool})
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead)
	for slug, body := range map[string]string{"abierto": "El índice zzduplica el trabajo.", "cerrado": "zzduplica en lo reservado"} {
		f.exec(t, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_name, body)
			SELECT id, 'land', '3', 'user', 'ana', $2 FROM projects WHERE slug = $1`, slug, body)
	}
	search := func(token, q string) (int, map[string]any, []any) {
		return f.send("GET", "/api/v1/search/change-comments?q="+url.QueryEscape(q), token, "")
	}
	code, obj, rows := search(ana, "zzduplica")
	if code != 200 || len(rows) != 2 {
		t.Fatalf("quien lee los dos: %d %v %v", code, obj, rows)
	}
	if _, _, rows = search(beto, "indice zzduplica"); len(rows) != 1 {
		t.Fatalf("solo lo que puede leer, sin tildes: %v", rows)
	}
	if first, _ := rows[0].(map[string]any); first["project"] != "abierto" || first["tx"] != float64(3) {
		t.Fatalf("resultado: %v", first)
	}
	if code, obj, _ = search(ana, "zzduplica agente:claude"); code != 422 || errCode(obj) != "invalid_query" {
		t.Fatalf("filtro que aquí no vale: %d %v", code, obj)
	}
	f.exec(t, `UPDATE conv_comments SET deleted_at = now() WHERE subject_kind = 'land'`)
	if _, _, rows = search(ana, "zzduplica"); len(rows) != 0 {
		t.Fatalf("lo borrado no sale: %v", rows)
	}
}
