package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// POST /issues/bulk: pide project.land, comprueba el valor antes de cambiar nada, dice por issue qué pasó y, al mover, pide
// project.land también en el destino.
func TestIssueBulkAPI(t *testing.T) {
	f := setup(t)
	f.withIssues()
	src := "/api/v1/projects/acme/abierto"
	dst := "/api/v1/projects/acme/cerrado"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	noLand := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	for _, title := range []string{"uno", "dos", "tres"} {
		if code, obj, _ := f.send("POST", src+"/issues", maint, `{"title":"`+title+`"}`); code != 201 {
			t.Fatalf("crear: %d %v", code, obj)
		}
	}
	const cerrar = `{"numbers":[1,2],"action":"close"}`
	if code, _, _ := f.send("POST", src+"/issues/bulk", "", cerrar); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	if code, obj, _ := f.send("POST", src+"/issues/bulk", noLand, cerrar); code != 403 {
		t.Fatalf("sin project.land: %d %v", code, obj)
	}
	for _, mal := range []string{
		`{"numbers":[],"action":"close"}`,
		`{"numbers":[0],"action":"close"}`,
		`{"numbers":[1],"action":"borrar"}`,
		`{"numbers":[1],"action":"close","value":"duplicate"}`,
		`{"numbers":[1],"action":"status","value":"hecho"}`,
		`{"numbers":[1],"action":"label","value":"no-existe"}`,
		`{"numbers":[1],"action":"transfer"}`,
	} {
		if code, obj, _ := f.send("POST", src+"/issues/bulk", maint, mal); code != 422 {
			t.Fatalf("%s: %d %v", mal, code, obj)
		}
	}

	code, obj, _ := f.send("POST", src+"/issues/bulk", maint, `{"numbers":[2,1,99,2],"action":"close","value":"not_planned"}`)
	if code != 200 || len(obj["done"].([]any)) != 2 || len(obj["failed"].([]any)) != 1 {
		t.Fatalf("cerrar: %d %v", code, obj)
	}
	if fallo := obj["failed"].([]any)[0].(map[string]any); fallo["number"].(float64) != 99 || fallo["code"] != "not_found" {
		t.Fatalf("el que no existe: %v", fallo)
	}
	if code, obj, _ := f.send("POST", src+"/issues/bulk", maint, cerrar); code != 200 || len(obj["skipped"].([]any)) != 2 {
		t.Fatalf("repetir: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", src+"/issues/1", maint, ""); code != 200 || obj["state"] != "closed" || obj["state_reason"] != "not_planned" {
		t.Fatalf("quedó cerrado: %d %v", code, obj)
	}

	// mover: un destino que no se lee es como uno que no existe, y el mismo proyecto no vale
	if code, obj, _ := f.send("POST", src+"/issues/bulk", beto, `{"numbers":[3],"action":"transfer","value":"cerrado"}`); code != 404 {
		t.Fatalf("destino que no se lee: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", src+"/issues/bulk", maint, `{"numbers":[3],"action":"transfer","value":"abierto"}`); code != 422 {
		t.Fatalf("mismo proyecto: %d %v", code, obj)
	}
	// «organización/proyecto» es el mismo proyecto que su slug
	mismo := `{"numbers":[3],"action":"transfer","value":"` + strings.Split(src, "/")[4] + `/abierto"}`
	if code, obj, _ := f.send("POST", src+"/issues/bulk", maint, mismo); code != 422 {
		t.Fatalf("%s: %d %v", mismo, code, obj)
	}
	code, obj, _ = f.send("POST", src+"/issues/bulk", maint, `{"numbers":[3,1],"action":"transfer","value":"cerrado"}`)
	if code != 200 || obj["project"] != "cerrado" || len(obj["moved"].([]any)) != 2 {
		t.Fatalf("mover: %d %v", code, obj)
	}
	if primero := obj["moved"].([]any)[0].(map[string]any); primero["from"].(float64) != 1 || primero["number"].(float64) != 1 {
		t.Fatalf("de menor a mayor: %v", obj["moved"])
	}
	if code, obj, _ := f.send("GET", dst+"/issues/2", maint, ""); code != 200 || obj["title"] != "tres" {
		t.Fatalf("el nuevo: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", src+"/issues/bulk", maint, `{"numbers":[3],"action":"transfer","value":"cerrado"}`); code != 200 || len(obj["skipped"].([]any)) != 1 {
		t.Fatalf("lo ya movido se salta: %d %v", code, obj)
	}
}

// Encolar en lote y de uno en uno: una persona, también con su token; a un agente se le rechaza aunque haga triaje.
func TestIssueBulkQueueAPI(t *testing.T) {
	f := setup(t)
	f.withIssues()
	if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.bot.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	src := "/api/v1/projects/acme/abierto"
	perms := []authz.Action{authz.ProjectRead, authz.ProjectComment, authz.ProjectLand}
	maint := f.token(t, f.ana, f.ana, perms...)
	bot := f.token(t, f.bot, f.ana, perms...)
	for _, title := range []string{"uno", "dos"} {
		if code, obj, _ := f.send("POST", src+"/issues", maint, `{"title":"`+title+`"}`); code != 201 {
			t.Fatalf("crear: %d %v", code, obj)
		}
	}
	const encolar = `{"numbers":[1,2],"action":"queue","value":"alta"}`
	if code, obj, _ := f.send("POST", src+"/issues/bulk", bot, encolar); code != 403 || errCode(obj) != "forbidden" {
		t.Fatalf("un agente no llena la cola: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", src+"/issues/1/queue", bot, `{}`); code != 403 {
		t.Fatalf("un agente no llena la cola de uno en uno: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", src+"/issues/bulk", maint, `{"numbers":[1],"action":"queue","value":"ya"}`); code != 422 {
		t.Fatalf("prioridad que no es: %d %v", code, obj)
	}
	if _, _, queued := f.send("GET", src+"/queue", maint, ""); len(queued) != 0 {
		t.Fatalf("quedó algo en la cola: %v", queued)
	}
	code, obj, _ := f.send("POST", src+"/issues/bulk", maint, encolar)
	if code != 200 || len(obj["done"].([]any)) != 2 {
		t.Fatalf("encolar: %d %v", code, obj)
	}
	if _, _, queued := f.send("GET", src+"/queue", maint, ""); len(queued) != 2 || queued[0].(map[string]any)["priority"] != "alta" {
		t.Fatalf("la cola: %v", queued)
	}
}

// Con `plan`, el lote va a lo que cuelga de un issue: a la cola entra lo abierto y sale todo; encolar sigue siendo de personas.
func TestIssueBulkPlanAPI(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	const src = "/api/v1/projects/acme/cerrado"
	if code, obj, _ := f.send("POST", src+"/issues/plan", ana, `{"title":"Plan","tasks":[{"id":"a","title":"Uno"},{"id":"b","title":"Dos","blocked_by":["a"]}]}`); code != 201 {
		t.Fatalf("plan: %d %v", code, obj)
	}
	const encolar = `{"plan":1,"action":"queue"}`
	if code, obj, _ := f.send("POST", src+"/issues/bulk", bot, encolar); code != 403 {
		t.Fatalf("un agente no llena la cola: %d %v", code, obj)
	}
	for _, mal := range []string{`{"plan":1,"numbers":[2],"action":"close"}`, `{"plan":1,"action":"parent","value":"2"}`, `{"plan":2,"action":"close"}`} {
		if code, obj, _ := f.send("POST", src+"/issues/bulk", ana, mal); code != 422 {
			t.Fatalf("%s: %d %v", mal, code, obj)
		}
	}
	if code, obj, _ := f.send("POST", src+"/issues/bulk", ana, encolar); code != 200 || len(obj["done"].([]any)) != 2 {
		t.Fatalf("encolar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", src+"/issues/bulk", ana, encolar); code != 200 || len(obj["done"].([]any)) != 0 || len(obj["skipped"].([]any)) != 2 {
		t.Fatalf("repetir: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", src+"/issues/bulk", ana, `{"plan":1,"action":"dequeue"}`); code != 200 || len(obj["done"].([]any)) != 2 || len(obj["skipped"].([]any)) != 1 {
		t.Fatalf("sacar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", src+"/issues/bulk", ana, `{"plan":1,"action":"close","value":"not_planned"}`); code != 200 || len(obj["done"].([]any)) != 2 {
		t.Fatalf("descartar el plan: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", src+"/issues/bulk", ana, encolar); code != 422 {
		t.Fatalf("sin nada abierto: %d %v", code, obj)
	}
}
