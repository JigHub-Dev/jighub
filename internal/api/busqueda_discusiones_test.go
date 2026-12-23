package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// GET /api/v1/search/discussions solo encuentra y solo cuenta lo que el token puede leer, sin lo oculto.
func TestAPIBuscarDiscusionesEnTodosLosProyectos(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.withCommunity()
	f.a.SetTools(api.Tools{SearchDB: f.pool})
	ctx := context.Background()
	if _, err := f.pool.Exec(ctx, `UPDATE projects SET discussions_on = true`); err != nil {
		t.Fatal(err)
	}
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead)
	for path, body := range map[string]string{
		"abierto": `{"category":"preguntas","title":"¿Cómo se despliega?","body":"Pregunto por el despliegue."}`,
		"cerrado": `{"category":"preguntas","title":"zzoculta: despliegue","body":"Secreto."}`,
	} {
		if code, obj, _ := f.send("POST", "/api/v1/projects/acme/"+path+"/discussions", ana, body); code != http.StatusCreated {
			t.Fatalf("abrir en %s: %d %v", path, code, obj)
		}
	}
	const search = "/api/v1/search/discussions"
	if code, _, _ := f.send("GET", search, "", ""); code != http.StatusUnauthorized {
		t.Fatalf("sin token: %d", code)
	}
	code, obj, rows := f.send("GET", search+"?q=desplie&answered=false&state=abierta", beto, "")
	if code != http.StatusOK || len(rows) != 1 {
		t.Fatalf("solo lo que puede leer: %d %v %v", code, obj, rows)
	}
	first, _ := rows[0].(map[string]any)
	if first["project"] != "abierto" || first["answered"] != false || strings.Contains(first["title"].(string), "zzoculta") {
		t.Fatalf("resultado: %v", first)
	}
	if _, _, rows = f.send("GET", search+"?answered=false", ana, ""); len(rows) != 2 {
		t.Fatalf("quien lee los dos ve los dos: %v", rows)
	}
	// Por organización y por tipo: de una que no existe no sale nada, y lo que no se lee tampoco cuenta.
	if _, _, rows = f.send("GET", search+"?org=acme", beto, ""); len(rows) != 1 {
		t.Fatalf("las de la organización que puede leer: %v", rows)
	}
	if code, obj, rows = f.send("GET", search+"?org=nadie", ana, ""); code != http.StatusOK || len(rows) != 0 {
		t.Fatalf("organización que no existe: %d %v %v", code, obj, rows)
	}
	if _, _, rows = f.send("GET", search+"?org=acme&kind=anuncio", ana, ""); len(rows) != 0 {
		t.Fatalf("no hay anuncios: %v", rows)
	}
	if _, _, rows = f.send("GET", search+"?kind=pregunta", ana, ""); len(rows) != 2 {
		t.Fatalf("las preguntas: %v", rows)
	}
	if code, obj, _ = f.send("GET", search+"?kind=otra", ana, ""); code != http.StatusBadRequest {
		t.Fatalf("tipo desconocido: %d %v", code, obj)
	}
	if _, _, rows = f.send("GET", search+"?author=yo", ana, ""); len(rows) != 2 {
		t.Fatalf("las mías: %v", rows)
	}
	if _, _, rows = f.send("GET", search+"?author=yo", beto, ""); len(rows) != 0 {
		t.Fatalf("beto no abrió ninguna: %v", rows)
	}
	long := strings.Repeat("a", 301)
	if code, obj, _ = f.send("GET", "/api/v1/projects/acme/abierto/discussions?q="+long, "", ""); code != http.StatusUnprocessableEntity {
		t.Fatalf("texto demasiado largo en la lista de un proyecto: %d %v", code, obj)
	}
	if code, obj, _ = f.send("GET", "/api/v1/projects/acme/abierto/discussions?author=yo", "", ""); code != http.StatusBadRequest {
		t.Fatalf("yo sin token: %d %v", code, obj)
	}
	if _, _, rows = f.send("GET", search+"?answered=true", ana, ""); len(rows) != 0 {
		t.Fatalf("ninguna respondida: %v", rows)
	}
	if err := f.q.HideDiscussion(ctx, store.HideDiscussionParams{ProjectID: f.pub.ID, Number: 1}); err != nil {
		t.Fatal(err)
	}
	if _, _, rows = f.send("GET", search+"?q=desplie", beto, ""); len(rows) != 0 {
		t.Fatalf("la oculta no sale: %v", rows)
	}
}
