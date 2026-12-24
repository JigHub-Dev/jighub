package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Traslado de un proyecto público a uno privado: el original no se queda con copias. Lo que después se borra, se oculta o se
// reescribe en el destino no lo lee un tercero en el origen, ni en la web, ni por la API, ni buscando, ni en el historial.
func TestIssueTransferLeavesNoReadableCopies(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "otro", Name: "Otro", JigdProject: "otro", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	e.sql(t, "UPDATE projects SET visibility = 'public' WHERE slug = 'jig'")
	src, dst := "/equipo/jig/issues", "/equipo/otro/issues"
	post := func(path string, form url.Values) {
		t.Helper()
		if w := e.post(t, path, form, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("POST %s: %d", path, w.Code)
		}
	}
	// id es el del comentario (o la descripción) de un proyecto cuyo texto contiene el dado.
	id := func(slug, text string) string {
		t.Helper()
		var out string
		if err := e.pool(t).QueryRow(ctx, "SELECT c.id::text FROM conv_comments c JOIN projects p ON p.id = c.project_id WHERE p.slug = $1 AND c.body LIKE '%' || $2 || '%'", slug, text).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	secrets := []string{"nabo-descripcion", "nabo-raiz", "nabo-respuesta"}
	titles := []string{"nabo-titulo", "nabo-antes"}
	link := `href="` + src + `/1"`

	post(src, url.Values{"titulo": {"nabo-antes"}, "body": {"nabo-descripcion"}})
	post(src+"/1/titulo", url.Values{"titulo": {"nabo-titulo"}})
	post(src+"/1/comentarios", url.Values{"body": {"nabo-raiz"}})
	post(src+"/1/comentarios", url.Values{"body": {"nabo-respuesta"}, "thread": {id("jig", "nabo-raiz")}})
	var originals []string
	for _, s := range secrets {
		originals = append(originals, id("jig", s))
	}

	if b := body(e.get(t, src+"?q=nabo-raiz")); !strings.Contains(b, link) {
		t.Fatal("antes del traslado la búsqueda lo encuentra")
	}

	post(src+"/1/transferir", url.Values{"proyecto": {"otro"}})
	post("/equipo/otro/comentarios/"+id("otro", "nabo-respuesta")+"/ocultar", url.Values{"motivo": {"spam"}})
	post("/equipo/otro/comentarios/"+id("otro", "nabo-raiz")+"/borrar", nil)
	post(dst+"/1/descripcion", url.Values{"body": {"ya limpia"}})

	// El original ya no admite reescribir la descripción que se fue.
	if w := e.post(t, src+"/1/descripcion", url.Values{"body": {"resucitada"}}, nil); w.Code != http.StatusConflict {
		t.Fatalf("reescribir la descripción que se fue: %d", w.Code)
	}

	e.cookie = nil // un tercero sin cuenta
	for _, path := range []string{
		src + "/1?original",
		"/api/v1/projects/equipo/jig/issues/1",
	} {
		unseen(t, expect(t, e.get(t, path), http.StatusOK), append(append(titles, "resucitada"), secrets...)...)
	}
	unseen(t, body(e.get(t, src+"?q=is%3Aclosed")), titles...)
	for _, c := range originals {
		unseen(t, body(e.get(t, "/equipo/jig/comentarios/"+c+"/historial")), secrets...)
	}
	for _, s := range append(titles, secrets...) {
		if b := expect(t, e.get(t, src+"?q="+url.QueryEscape("is:closed "+s)), http.StatusOK); strings.Contains(b, link) {
			t.Errorf("la búsqueda encuentra el original por %q", s)
		}
	}
	// Y no sabe a dónde fue.
	unseen(t, body(e.get(t, src+"/1?original")), "otro#1", `href="`+dst)

	// Quedan borrados en blando, con su copia en el historial.
	var deleted, kept int
	if err := e.pool(t).QueryRow(ctx, `SELECT count(*) FILTER (WHERE c.deleted_at IS NOT NULL),
		count(*) FILTER (WHERE EXISTS (SELECT 1 FROM conv_revisions r WHERE r.comment_id = c.id AND r.action = 'delete'))
		FROM conv_comments c JOIN projects p ON p.id = c.project_id WHERE p.slug = 'jig'`).Scan(&deleted, &kept); err != nil || deleted != 3 || kept != 3 {
		t.Fatalf("originales: %d borrados, %d con historial (%v)", deleted, kept, err)
	}
}

// Una descripción oculta por moderación llega oculta al destino: el traslado no la destapa.
func TestIssueTransferKeepsHiddenDescriptionHidden(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "otro", Name: "Otro", JigdProject: "otro", Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	if w := e.post(t, "/equipo/jig/issues", url.Values{"titulo": {"Con texto oculto"}, "body": {"nabo-oculto"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	e.sql(t, `INSERT INTO conv_moderation (project_id, subject_kind, subject_key, kind, comment_id, reason, by_name)
		SELECT project_id, subject_kind, subject_key, 'hidden', id, 'spam', 'ana' FROM conv_comments WHERE body = 'nabo-oculto'`)
	if w := e.post(t, "/equipo/jig/issues/1/transferir", url.Values{"proyecto": {"otro"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("transferir: %d", w.Code)
	}
	e.cookie = nil
	unseen(t, expect(t, e.get(t, "/equipo/otro/issues/1"), http.StatusOK), "nabo-oculto")
	unseen(t, expect(t, e.get(t, "/api/v1/projects/equipo/otro/issues/1"), http.StatusOK), "nabo-oculto")
}
