package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/tokens"
)

// Dependencias entre proyectos por la API: project.land en los dos con el token usado, y quien no lee el otro no ve ni cuenta nada.
func TestProjectRelationsAPI(t *testing.T) {
	f := setup(t)
	f.withIssues()
	pub := "/api/v1/projects/acme/abierto"
	priv := "/api/v1/projects/acme/cerrado"
	rel := pub + "/issues/1/project-relations"
	perms := []authz.Action{authz.ProjectRead, authz.ProjectComment, authz.ProjectLand}
	ana := f.token(t, f.ana, f.ana, perms...)
	beto := f.token(t, f.beto, f.beto, perms...)
	noLand := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment)
	only, _, err := f.tok.Create(context.Background(), f.caller(f.ana), tokens.CreateInput{Owner: f.ana, Name: "solo", Permissions: perms, ProjectIDs: []uuid.UUID{f.pub.ID}})
	if err != nil {
		t.Fatal(err)
	}
	for path, title := range map[string]string{pub: "Espera", priv: "Plan secreto"} {
		if code, obj, _ := f.send("POST", path+"/issues", ana, `{"title":"`+title+`"}`); code != 201 {
			t.Fatalf("crear %s: %d %v", title, code, obj)
		}
	}
	body := `{"relation":"blocked_by","project":"cerrado","number":1}`
	for _, c := range []struct {
		name, token, body string
		code              int
	}{
		{"sin token", "", body, 401},
		{"sin project.land", noLand, body, 403},
		{"no lee el otro", beto, body, 404},
		{"token de un solo proyecto", only, body, 404},
		{"proyecto que no existe", ana, `{"relation":"blocked_by","project":"nada","number":1}`, 404},
		{"sin proyecto", ana, `{"relation":"blocked_by","number":1}`, 422},
		{"relación rara", ana, `{"relation":"parent_of","project":"cerrado","number":1}`, 422},
		{"issue que no existe", ana, `{"relation":"blocked_by","project":"cerrado","number":9}`, 422},
		{"mismo proyecto", ana, `{"relation":"blocked_by","project":"abierto","number":1}`, 422},
	} {
		if code, obj, _ := f.send("POST", rel, c.token, c.body); code != c.code {
			t.Errorf("%s: %d %v", c.name, code, obj)
		}
	}
	code, obj, _ := f.send("POST", rel, ana, body)
	if code != 200 || len(obj["project_relations"].([]any)) != 1 {
		t.Fatalf("relacionar: %d %v", code, obj)
	}
	code, obj, _ = f.send("GET", pub+"/issues/1", ana, "")
	if code != 200 || obj["blocked"] != true || len(obj["project_relations"].([]any)) != 1 {
		t.Fatalf("quien lee los dos: %d %v", code, obj)
	}
	// Quien no lee `cerrado` recibe la ficha como si la relación no existiera: ni lista, ni marca, ni rastro del nombre.
	for name, token := range map[string]string{"anónimo": "", "beto": beto, "token de un solo proyecto": only} {
		for _, path := range []string{pub + "/issues/1", rel, pub + "/issues"} {
			code, obj, arr := f.send("GET", path, token, "")
			raw, _ := json.Marshal([]any{obj, arr})
			if code != 200 || strings.Contains(string(raw), "cerrado") || strings.Contains(string(raw), "secreto") || obj["blocked"] == true {
				t.Errorf("%s %s: %d %s", name, path, code, raw)
			}
		}
	}
	// ni la quita
	for name, token := range map[string]string{"beto": beto, "token de un solo proyecto": only} {
		if code, obj, _ := f.send("DELETE", rel+"/blocked_by/cerrado/1", token, ""); code != 404 {
			t.Errorf("%s quita: %d %v", name, code, obj)
		}
	}
	// desde el otro lado cierra el ciclo
	if code, obj, _ = f.send("POST", priv+"/issues/1/project-relations", ana, `{"relation":"blocked_by","project":"abierto","number":1}`); code != 409 {
		t.Fatalf("ciclo: %d %v", code, obj)
	}
	if code, obj, _ = f.send("DELETE", rel+"/blocked_by/cerrado/1", ana, ""); code != 200 || len(obj["project_relations"].([]any)) != 0 {
		t.Fatalf("quitar: %d %v", code, obj)
	}
	// sub-issues: los mismos permisos y la misma reserva
	sub := `{"relation":"sub_issue","project":"cerrado","number":1}`
	if code, obj, _ = f.send("POST", rel, only, sub); code != 404 {
		t.Fatalf("sub_issue con token de un proyecto: %d %v", code, obj)
	}
	if code, obj, _ = f.send("POST", rel, ana, sub); code != 200 || len(obj["project_relations"].([]any)) != 1 {
		t.Fatalf("sub_issue: %d %v", code, obj)
	}
	for _, path := range []string{pub + "/issues/1", rel, pub + "/issues/1/sub-issues"} {
		code, obj, arr := f.send("GET", path, "", "")
		raw, _ := json.Marshal([]any{obj, arr})
		if code != 200 || strings.Contains(string(raw), "cerrado") || strings.Contains(string(raw), "secreto") {
			t.Errorf("anónimo %s: %d %s", path, code, raw)
		}
	}
	if code, obj, _ = f.send("DELETE", rel+"/sub_issue/cerrado/1", ana, ""); code != 200 || len(obj["project_relations"].([]any)) != 0 {
		t.Fatalf("quitar sub_issue: %d %v", code, obj)
	}
	// un padre de otro proyecto que se sustituye: solo quien lee ese proyecto sabe que lo hubo
	if code, obj, _ = f.send("POST", rel, ana, `{"relation":"parent","project":"cerrado","number":1}`); code != 200 {
		t.Fatalf("parent: %d %v", code, obj)
	}
	if code, obj, _ = f.send("POST", pub+"/issues", ana, `{"title":"Padre nuevo"}`); code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	if code, obj, _ = f.send("PATCH", pub+"/issues/1", ana, `{"parent":2}`); code != 200 {
		t.Fatalf("sustituir: %d %v", code, obj)
	}
	code, obj, _ = f.send("GET", pub+"/issues/1", ana, "")
	if past, _ := obj["previous_parents"].([]any); code != 200 || len(past) != 1 {
		t.Fatalf("quien lee los dos: %d %v", code, obj)
	}
	for name, token := range map[string]string{"anónimo": "", "beto": beto, "token de un solo proyecto": only} {
		code, obj, _ := f.send("GET", pub+"/issues/1", token, "")
		raw, _ := json.Marshal(obj)
		if _, has := obj["previous_parents"]; code != 200 || has || strings.Contains(string(raw), "cerrado") || strings.Contains(string(raw), "secreto") {
			t.Errorf("%s: %d %s", name, code, raw)
		}
	}
}
