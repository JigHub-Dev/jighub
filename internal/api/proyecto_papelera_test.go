package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// La etiqueta y el hito que borra un agente vuelven a donde estaban; eliminarlos para siempre es de personas, y lo que
// borra una persona no pasa por la papelera.
func TestPapeleraDeProyecto(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	f.withIssues()
	f.botEnCerrado(t, "maintainer")
	base := "/api/v1/projects/acme/cerrado"
	perms := []authz.Action{authz.ProjectRead, authz.ProjectLand, authz.ProjectSettings, authz.ProjectComment, authz.UserRead}
	bot := f.token(t, f.bot, f.ana, perms...)
	persona := f.token(t, f.ana, f.ana, perms...)
	lector := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.UserRead)

	pide := func(want int, method, path, tok, body string) map[string]any {
		t.Helper()
		code, obj, _ := f.send(method, base+path, tok, body)
		if code != want {
			t.Fatalf("%s %s: %d %v, esperaba %d", method, path, code, obj, want)
		}
		return obj
	}
	papelera := func(tok string) []any {
		t.Helper()
		return pide(200, "GET", "/removed", tok, "")["data"].([]any)
	}
	ultima := func(kind string) string {
		t.Helper()
		list := papelera(bot)
		if len(list) == 0 {
			t.Fatalf("papelera vacía, esperaba %s", kind)
		}
		e := list[0].(map[string]any)
		if e["kind"] != kind {
			t.Fatalf("papelera: %v, esperaba %s", e, kind)
		}
		return e["id"].(string)
	}

	hito := pide(201, "POST", "/milestones", persona, `{"title":"v1","description":"la primera"}`)["id"].(string)
	pide(201, "POST", "/labels", persona, `{"name":"fallo","color":"ff0000"}`)
	pide(201, "POST", "/issues", persona, `{"title":"uno"}`)
	pide(200, "PATCH", "/issues/1", persona, `{"labels":["fallo"],"milestone":"v1"}`)
	puesto := func() (labels int, milestone bool) {
		t.Helper()
		issue := pide(200, "GET", "/issues/1", persona, "")
		list, _ := issue["labels"].([]any)
		return len(list), issue["milestone"] != nil
	}
	if n, m := puesto(); n != 1 || !m {
		t.Fatalf("antes: %d %v", n, m)
	}

	pide(204, "DELETE", "/labels/fallo", bot, "")
	pide(204, "DELETE", "/milestones/"+hito, bot, "")
	if n, m := puesto(); n != 0 || m {
		t.Fatalf("borrados: %d %v", n, m)
	}
	id := ultima("milestone")
	if len(papelera(lector)) != 0 {
		t.Fatal("sin el permiso del tipo no se ve")
	}
	if got := pide(403, "DELETE", "/removed/"+id, bot, ""); errCode(got) != "people_only" {
		t.Fatalf("un agente no elimina para siempre: %v", got)
	}
	pide(403, "POST", "/removed/"+id+"/restore", lector, "")
	pide(200, "POST", "/removed/"+id+"/restore", bot, "")
	label := ultima("label")
	pide(201, "POST", "/labels", persona, `{"name":"fallo","color":"00ff00"}`)
	pide(409, "POST", "/removed/"+label+"/restore", bot, "")
	pide(204, "DELETE", "/labels/fallo", persona, "")
	pide(200, "POST", "/removed/"+label+"/restore", bot, "")
	if n, m := puesto(); n != 1 || !m {
		t.Fatalf("restaurados: %d %v", n, m)
	}

	// solo una persona vacía; lo que borra una persona no se guarda
	pide(204, "DELETE", "/milestones/"+hito, bot, "")
	id = ultima("milestone")
	pide(204, "DELETE", "/removed/"+id, persona, "")
	pide(404, "POST", "/removed/"+id+"/restore", persona, "")
	pide(204, "DELETE", "/labels/fallo", persona, "")
	if list := papelera(persona); len(list) != 0 {
		t.Fatalf("lo que borra una persona no va a la papelera: %v", list)
	}
}
