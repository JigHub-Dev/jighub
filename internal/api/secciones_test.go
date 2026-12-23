package api_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestAPISeccionesApagadas(t *testing.T) {
	f := withAccounts(t)
	f.withIssues()
	f.withWiki()
	ctx := context.Background()
	for _, u := range []store.User{f.ana, f.bot} {
		if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &u.ID, Role: "maintainer"}); err != nil {
			t.Fatal(err)
		}
	}
	const project = "/api/v1/projects/acme/abierto"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectSettings)
	agent := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectSettings)
	reader := f.token(t, f.beto, f.beto, authz.ProjectRead)
	if code, obj, _ := f.send("POST", project+"/issues", maint, `{"title":"Antes de apagar"}`); code != http.StatusCreated {
		t.Fatalf("crear: %d %v", code, obj)
	}

	const off = `{"sections":{"issues":false,"wiki":false}}`
	if code, obj, _ := f.send("PATCH", project, reader, off); code != http.StatusForbidden {
		t.Fatalf("sin project.settings: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", project, agent, off); code != http.StatusForbidden {
		t.Fatalf("un agente sin project.sections no cambia las secciones: %d %v", code, obj)
	}
	// Con project.sections marcado sí las apaga, pero no vuelve a enseñar lo guardado.
	marked := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectSettings, authz.ProjectSections)
	if code, obj, _ := f.send("PATCH", project, marked, off); code != http.StatusOK {
		t.Fatalf("agente con project.sections: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", project, marked, `{"sections":{"wiki":true}}`); code != http.StatusOK {
		t.Fatalf("un agente enciende una sección vacía: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", project, marked, `{"sections":{"issues":true}}`); code != http.StatusForbidden {
		t.Fatalf("un agente no enciende una sección con contenido: %d %v", code, obj)
	}
	code, obj, _ := f.send("PATCH", project, maint, off)
	if code != http.StatusOK {
		t.Fatalf("apagar: %d %v", code, obj)
	}
	if s, _ := obj["sections"].(map[string]any); s["issues"] != false || s["wiki"] != false || s["discussions"] != true {
		t.Fatalf("secciones: %v", obj["sections"])
	}

	for _, c := range []struct{ method, path, token, body string }{
		{"GET", "/issues", reader, ""},
		{"GET", "/issues", "", ""},
		{"GET", "/issues/1", reader, ""},
		{"POST", "/issues", maint, `{"title":"Apagados"}`},
		{"GET", "/milestones", reader, ""},
		{"GET", "/wiki/pages", reader, ""},
		{"POST", "/wiki/pages", maint, `{"title":"Inicio","body":"Hola"}`},
	} {
		if code, obj, _ := f.send(c.method, project+c.path, c.token, c.body); code != http.StatusNotFound || errCode(obj) != "section_off" {
			t.Errorf("%s %s con la sección apagada: %d %v", c.method, c.path, code, obj)
		}
	}

	// En un proyecto que no se puede leer la respuesta no cambia: no dice que exista ni qué tiene apagado.
	f.exec(t, `UPDATE projects SET issues_off = true WHERE id = $1`, f.priv.ID)
	if code, obj, _ := f.send("GET", "/api/v1/projects/acme/cerrado/issues", "", ""); code != http.StatusNotFound || errCode(obj) != "not_found" {
		t.Errorf("privado: %d %v", code, obj)
	}

	if code, obj, _ := f.send("PATCH", "/api/v1/projects/acme/cerrado", marked, off); code != http.StatusNotFound && code != http.StatusForbidden {
		t.Errorf("un agente no toca un proyecto ajeno: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", project, maint, `{"sections":{"issues":true}}`); code != http.StatusOK {
		t.Fatalf("encender: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", project+"/issues/1", reader, ""); code != http.StatusOK || obj["title"] != "Antes de apagar" {
		t.Errorf("al encender vuelve todo: %d %v", code, obj)
	}
}
