package api_test

import (
	"testing"

	"jighub/internal/authz"
)

func TestIssueRelationsAPI(t *testing.T) {
	f := setup(t)
	f.withIssues()
	base := "/api/v1/projects/acme/abierto"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	reader := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	for _, title := range []string{"Epica", "Pieza uno", "Pieza dos", "Previo"} {
		if code, obj, _ := f.send("POST", base+"/issues", maint, `{"title":"`+title+`"}`); code != 201 {
			t.Fatalf("crear %s: %d %v", title, code, obj)
		}
	}
	// sin triaje no se tocan las relaciones
	if code, _, _ := f.send("PATCH", base+"/issues/2", reader, `{"parent":1}`); code != 403 {
		t.Fatalf("parent sin triaje: %d", code)
	}
	// el padre fija a sus hijos; el hijo se entera
	code, obj, _ := f.send("PATCH", base+"/issues/1", maint, `{"sub_issues":[2,3]}`)
	subs, _ := obj["sub_issues"].([]any)
	if code != 200 || len(subs) != 2 || obj["sub_issues_total"].(float64) != 2 || obj["sub_issues_closed"].(float64) != 0 {
		t.Fatalf("sub_issues: %d %v", code, obj)
	}
	if code, obj, _ = f.send("GET", base+"/issues/2", "", ""); code != 200 || obj["parent"].(float64) != 1 {
		t.Fatalf("parent del hijo: %d %v", code, obj)
	}
	// dependencias: #4 bloquea a #2; ciclos y números raros
	if code, obj, _ = f.send("PATCH", base+"/issues/2", maint, `{"blocked_by":[4]}`); code != 200 || obj["blocked"] != true || len(obj["blocked_by"].([]any)) != 1 {
		t.Fatalf("blocked_by: %d %v", code, obj)
	}
	if code, obj, _ = f.send("PATCH", base+"/issues/4", maint, `{"blocked_by":[2]}`); code != 409 || errCode(obj) != "conflict" {
		t.Fatalf("ciclo: %d %v", code, obj)
	}
	if code, obj, _ = f.send("PATCH", base+"/issues/1", maint, `{"parent":2}`); code != 409 {
		t.Fatalf("ciclo de padres: %d %v", code, obj)
	}
	if code, obj, _ = f.send("PATCH", base+"/issues/1", maint, `{"parent":1}`); code != 422 {
		t.Fatalf("a sí mismo: %d %v", code, obj)
	}
	if code, obj, _ = f.send("PATCH", base+"/issues/1", maint, `{"blocking":[99]}`); code != 422 {
		t.Fatalf("inexistente: %d %v", code, obj)
	}
	// la lista trae los escalares y se filtra por ellos
	code, _, arr := f.send("GET", base+"/issues?q=bloqueado:si", "", "")
	if code != 200 || len(arr) != 1 || arr[0].(map[string]any)["number"].(float64) != 2 {
		t.Fatalf("bloqueado:si: %d %v", code, arr)
	}
	if code, _, arr = f.send("GET", base+"/issues?q=padre:%231", "", ""); code != 200 || len(arr) != 2 {
		t.Fatalf("padre:#1: %d %v", code, arr)
	}
	// cerrar un padre con hijos abiertos avisa y cierra igual
	code, obj, _ = f.send("PATCH", base+"/issues/1", maint, `{"state":"closed"}`)
	warns, _ := obj["warnings"].([]any)
	if code != 200 || obj["state"] != "closed" || len(warns) != 1 {
		t.Fatalf("cerrar con hijos: %d %v", code, obj)
	}
	// cerrar el bloqueador libera al bloqueado; quitar el padre vacía la lista
	if code, obj, _ = f.send("PATCH", base+"/issues/4", maint, `{"state":"closed"}`); code != 200 {
		t.Fatalf("cerrar bloqueador: %d %v", code, obj)
	}
	if code, obj, _ = f.send("GET", base+"/issues/2", "", ""); code != 200 || obj["blocked"] != false {
		t.Fatalf("desbloqueado: %d %v", code, obj)
	}
	if code, obj, _ = f.send("PATCH", base+"/issues/2", maint, `{"parent":0,"blocked_by":[]}`); code != 200 || obj["parent"] != nil || len(obj["blocked_by"].([]any)) != 0 {
		t.Fatalf("quitar: %d %v", code, obj)
	}
}
