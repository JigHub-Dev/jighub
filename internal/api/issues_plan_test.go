package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// POST /issues/plan y GET /issues/{number}/plan: los permisos de crear cada cosa a mano, todo o nada, sin duplicar al
// reintentar, y la cola solo para quien es del proyecto.
func TestIssuePlanAPI(t *testing.T) {
	f := setup(t)
	f.withIssues()
	if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.bot.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	src, priv := "/api/v1/projects/acme/abierto", "/api/v1/projects/acme/cerrado"
	perms := []authz.Action{authz.ProjectRead, authz.ProjectComment, authz.ProjectLand}
	maint := f.token(t, f.ana, f.ana, perms...)
	noLand := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment)
	bot := f.token(t, f.bot, f.ana, perms...)
	beto := f.token(t, f.beto, f.beto, perms...)

	const plan = `{"title":"Épica","labels":["mejora"],"tasks":[
		{"id":"a","title":"Base","labels":["bug"],"queue":true,"priority":"alta"},
		{"id":"b","title":"Encima","blocked_by":["a"],"queue":true,"needs":["go"],"folders":["docs/"],"size":"grande","level":"medio"},
		{"id":"c","title":"Aparte"}]}`
	if code, _, _ := f.send("POST", src+"/issues/plan", "", plan); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	if code, obj, _ := f.send("POST", src+"/issues/plan", noLand, plan); code != 403 {
		t.Fatalf("sin project.land: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", src+"/issues/plan", bot, plan); code != 403 || errCode(obj) != "forbidden" {
		t.Fatalf("un agente no llena la cola: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/issues/plan", beto, plan); code != 404 {
		t.Fatalf("proyecto que no lee: %d %v", code, obj)
	}
	for _, mal := range []string{
		`{"title":"x","tasks":[]}`,
		`{"title":"x","tasks":[{"id":"a","title":"a","blocked_by":["a"]}]}`,
		`{"title":"x","tasks":[{"id":"a","title":"a","blocked_by":["b"]},{"id":"b","title":"b","blocked_by":["a"]}]}`,
		`{"title":"x","tasks":[{"id":"a","title":"a","blocked_by":["z"]}]}`,
		`{"title":"x","tasks":[{"id":"a","title":"a"},{"id":"a","title":"b"}]}`,
		`{"title":"x","tasks":[{"id":"a","title":"a","priority":"alta"}]}`,
		`{"title":"x","tasks":[{"id":"a","title":"a","size":"enorme"}]}`,
		`{"title":"x","tasks":[{"id":"a","title":"a","queue":true,"size":"enorme"}]}`,
		`{"title":"x","tasks":[{"id":"a","title":"a"},{"id":"b","title":"b","labels":["no-existe"]}]}`,
		`{"title":"x","tasks":[{"id":"a","title":"a"},{"id":"b","title":" "}]}`,
	} {
		if code, obj, _ := f.send("POST", src+"/issues/plan", maint, mal); code != 422 {
			t.Fatalf("%s: %d %v", mal, code, obj)
		}
	}
	// Lo que un agente no puede dejar apuntado dice cómo mandarlo: sin esos campos, con queue o sin él.
	for body, want := range map[string]string{
		`{"title":"x","tasks":[{"id":"a","title":"a","priority":"alta"}]}`:           "quita priority o pon queue: true",
		`{"title":"x","tasks":[{"id":"a","title":"a","queue":true,"level":"alto"}]}`: "sin `queue` ni `priority`",
	} {
		if _, obj, _ := f.send("POST", src+"/issues/plan", bot, body); !strings.Contains(fmt.Sprint(obj), want) {
			t.Errorf("%s: el error no dice qué hacer: %v", body, obj)
		}
	}
	// De todo lo rechazado no quedó nada.
	if code, obj, _ := f.send("GET", src+"/issues/1", maint, ""); code != 404 {
		t.Fatalf("quedó algo creado: %d %v", code, obj)
	}

	send := func() (int, map[string]any) {
		req := httptest.NewRequest("POST", src+"/issues/plan", strings.NewReader(plan))
		req.RemoteAddr = "198.51.100.3:5555"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+maint)
		req.Header.Set("Idempotency-Key", "plan-1")
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, req)
		var obj map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &obj)
		return w.Code, obj
	}
	code, obj := send()
	if code != 201 || obj["number"].(float64) != 1 || len(obj["tasks"].([]any)) != 3 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	if last := obj["tasks"].([]any)[2].(map[string]any); last["id"] != "c" || last["number"].(float64) != 4 || last["queued"] == true {
		t.Fatalf("en el orden del envío: %v", last)
	}
	if code, again := send(); code != 201 || again["number"].(float64) != 1 {
		t.Fatalf("reintento: %d %v", code, again)
	}
	if code, obj, _ := f.send("GET", src+"/issues/5", maint, ""); code != 404 {
		t.Fatalf("el reintento duplicó: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", src+"/issues/3", maint, ""); code != 200 || obj["parent"].(float64) != 1 || obj["blocked"] != true {
		t.Fatalf("la segunda tarea: %d %v", code, obj)
	}

	// Talla, nivel y carpetas quedan como puestos a mano.
	_, _, queued := f.send("GET", src+"/queue", maint, "")
	var second map[string]any
	for _, x := range queued {
		if it := x.(map[string]any); it["number"].(float64) == 3 {
			second = it
		}
	}
	if second == nil || second["size"] != "grande" || second["level"] != "medio" || len(second["folders"].([]any)) != 1 || second["folders"].([]any)[0] != "docs" {
		t.Fatalf("lo que pide la tarea: %v", queued)
	}

	code, obj, _ = f.send("GET", src+"/issues/1/plan", maint, "")
	if code != 200 || obj["total"].(float64) != 3 || obj["blocked"].(float64) != 1 || obj["pending"].(float64) != 2 {
		t.Fatalf("avance: %d %v", code, obj)
	}
	if first := obj["tasks"].([]any)[0].(map[string]any); first["queued"] != true {
		t.Fatalf("un miembro ve la cola: %v", first)
	}
	if code, obj, _ := f.send("POST", src+"/queue/next", bot, `{}`); code != 200 || obj["number"].(float64) != 2 {
		t.Fatalf("sale la primera: %d %v", code, obj)
	}
	code, obj, _ = f.send("GET", src+"/issues/1/plan", maint, "")
	if code != 200 || obj["in_progress"].(float64) != 1 {
		t.Fatalf("en curso: %d %v", code, obj)
	}
	// Sin cuenta se ve el avance del proyecto público, pero nada de la cola.
	code, obj, _ = f.send("GET", src+"/issues/1/plan", "", "")
	if code != 200 || obj["in_progress"].(float64) != 0 {
		t.Fatalf("anónimo: %d %v", code, obj)
	}
	if first := obj["tasks"].([]any)[0].(map[string]any); first["queued"] != nil || first["agent"] != nil {
		t.Fatalf("la cola es de los miembros: %v", first)
	}
	if code, obj, _ := f.send("GET", priv+"/issues/1/plan", beto, ""); code != 404 {
		t.Fatalf("privado: %d %v", code, obj)
	}
	// Sin cola, un agente sí puede: es abrir issues y relacionarlos.
	if code, obj, _ := f.send("POST", src+"/issues/plan", bot, `{"title":"Otra","tasks":[{"id":"a","title":"a"}]}`); code != 201 {
		t.Fatalf("agente sin cola: %d %v", code, obj)
	}
}

// POST /issues/{number}/plan reparte uno que ya existe: mismos permisos y todo o nada, y la cola no da el padre mientras sus
// partes estén en ella.
func TestIssueSplitAPI(t *testing.T) {
	f := setup(t)
	f.withIssues()
	src := "/api/v1/projects/acme/abierto"
	perms := []authz.Action{authz.ProjectRead, authz.ProjectComment, authz.ProjectLand}
	maint := f.token(t, f.ana, f.ana, perms...)
	noLand := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment)
	if code, obj, _ := f.send("POST", src+"/issues", maint, `{"title":"Grande"}`); code != 201 {
		t.Fatalf("abrir: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", src+"/issues/1/queue", maint, `{}`); code != 204 {
		t.Fatalf("encolar el padre: %d %v", code, obj)
	}
	const tasks = `{"tasks":[{"id":"a","title":"Base","queue":true},{"id":"b","title":"Encima","blocked_by":["a"]}]}`
	if code, obj, _ := f.send("POST", src+"/issues/1/plan", noLand, tasks); code != 403 {
		t.Fatalf("sin project.land: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", src+"/issues/9/plan", maint, tasks); code != 404 {
		t.Fatalf("no existe: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", src+"/issues/1/plan", maint, `{"tasks":[{"id":"a","title":"a"},{"id":"b","title":" "}]}`); code != 422 {
		t.Fatalf("una mala: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", src+"/issues/2", maint, ""); code != 404 {
		t.Fatalf("quedó algo creado: %d %v", code, obj)
	}
	code, obj, _ := f.send("POST", src+"/issues/1/plan", maint, tasks)
	if code != 201 || obj["number"].(float64) != 1 || len(obj["tasks"].([]any)) != 2 {
		t.Fatalf("repartir: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", src+"/issues/3", maint, ""); code != 200 || obj["parent"].(float64) != 1 || obj["blocked"] != true {
		t.Fatalf("la segunda tarea: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", src+"/queue/next", maint, `{"agent":"claude-1"}`); code != 200 || obj["number"].(float64) != 2 {
		t.Fatalf("sale la tarea y no el padre: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", src+"/queue/next", maint, `{"agent":"claude-2"}`); code != 200 || obj["taken"] != false {
		t.Fatalf("el padre espera a sus partes: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", src+"/issues/3", maint, `{"state":"closed"}`); code != 200 {
		t.Fatalf("cerrar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", src+"/issues/3/plan", maint, tasks); code != 422 {
		t.Fatalf("un cerrado no se reparte: %d %v", code, obj)
	}
}

// Un agente deja apuntado en su plan lo que pide cada tarea: al meterla una persona en la cola, entra con ello.
func TestIssuePlanHintsAPI(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	const src = "/api/v1/projects/acme/cerrado"
	if code, obj, _ := f.send("POST", src+"/issues/plan", bot, `{"title":"Plan","tasks":[{"id":"a","title":"Uno","folders":["docs"],"size":"grande"}]}`); code != 201 {
		t.Fatalf("plan: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", src+"/issues/bulk", ana, `{"plan":1,"action":"queue"}`); code != 200 || len(obj["done"].([]any)) != 1 {
		t.Fatalf("encolar: %d %v", code, obj)
	}
	code, _, list := f.send("GET", src+"/queue", ana, "")
	if code != 200 || len(list) != 1 {
		t.Fatalf("cola: %d %v", code, list)
	}
	if first, _ := list[0].(map[string]any); first["size"] != "grande" || fmt.Sprint(first["folders"]) != "[docs]" {
		t.Fatalf("sin lo apuntado: %v", first)
	}
}
