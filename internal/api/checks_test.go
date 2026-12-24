package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/checks"
	"jighub/internal/quota"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

func (f *fixture) withChecks(t *testing.T) *checks.Service {
	t.Helper()
	wh := f.withTools(t)
	svc := checks.New(f.pool, f.q)
	svc.OnReport = webhooks.Bridge{S: wh}.CheckReported
	f.a.SetChecks(api.CheckTools{Checks: svc})
	return svc
}

func TestChecksAPI(t *testing.T) {
	f := setup(t)
	svc := f.withChecks(t)
	f.seedTrunk(t, f.pub, 3)
	f.seedTrunk(t, f.priv, 1)
	base := "/api/v1/projects/acme/abierto"
	if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	ci := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectChecks)
	rd := f.token(t, f.ana, f.ana, authz.ProjectRead)
	landOnly := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	hooks := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings)
	body := func(name, state string) string {
		return `{"name":"` + name + `","state":"` + state + `","summary":"412 pruebas","url":"https://ci.example.com/runs/1"}`
	}

	// Un receptor de webhooks para check.reported.
	r := newRecv()
	defer r.srv.Close()
	if code, obj, _ := f.send("POST", base+"/webhooks", hooks, `{"name":"ci","url":"`+r.srv.URL+`","events":["check.reported"]}`); code != 201 {
		t.Fatalf("webhook: %d %v", code, obj)
	}

	// Permisos: sin token 401, solo lectura y project.land sin project.checks 403.
	if code, _, _ := f.send("POST", base+"/changes/2/checks", "", body("ci/build", "success")); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	for _, tok := range []string{rd, landOnly} {
		if code, obj, _ := f.send("POST", base+"/changes/2/checks", tok, body("ci/build", "success")); code != 403 || errCode(obj) != "forbidden" {
			t.Fatalf("sin project.checks: %d %v", code, obj)
		}
	}
	// Un contribuidor sin token que declare el permiso tampoco: manda el alcance del token.
	if code, _, _ := f.send("POST", base+"/changes/2/checks", f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment), body("x", "success")); code != 403 {
		t.Fatalf("token sin el permiso: %d", code)
	}

	// Validaciones.
	for _, c := range []struct {
		body, what string
	}{
		{`{"name":"","state":"success"}`, "nombre vacío"},
		{`{"name":"x","state":"verde"}`, "estado desconocido"},
		{`{"name":"x","state":"success","summary":"` + strings.Repeat("a", 281) + `"}`, "resumen largo"},
		{`{"name":"x","state":"success","url":"http://ci.example.com"}`, "url http"},
		{`{"name":"` + strings.Repeat("n", 81) + `","state":"success"}`, "nombre largo"},
	} {
		if code, obj, _ := f.send("POST", base+"/changes/2/checks", ci, c.body); code != 422 || errCode(obj) != "invalid" {
			t.Errorf("%s: %d %v", c.what, code, obj)
		}
	}
	if code, obj, _ := f.send("POST", base+"/changes/2/checks", ci, `no es json`); code != 400 {
		t.Errorf("json roto: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/changes/9/checks", ci, body("ci/build", "success")); code != 404 || errCode(obj) != "not_found" {
		t.Fatalf("@N que no existe: %d %v", code, obj)
	}

	// Crear, actualizar el mismo nombre y reportar otro.
	code, obj, _ := f.send("POST", base+"/changes/2/checks", ci, `{"name":"ci/build","state":"pending"}`)
	if code != 200 || obj["state"] != "pending" || obj["name"] != "ci/build" || obj["reported_by"].(map[string]any)["handle"] != "ana" {
		t.Fatalf("crear: %d %v", code, obj)
	}
	if code, obj, _ = f.send("POST", "/api/v1/projects/acme/abierto/changes/@2/checks", ci, body("ci/build", "failure")); code != 200 || obj["state"] != "failure" || obj["url"] != "https://ci.example.com/runs/1" {
		t.Fatalf("actualizar (con @2): %d %v", code, obj)
	}
	if code, _, _ := f.send("POST", base+"/changes/2/checks", ci, body("ci/build", "failure")); code != 200 { // idéntico: no avisa de nuevo
		t.Fatalf("idéntico: %d", code)
	}
	if code, _, _ := f.send("POST", base+"/changes/2/checks", ci, body("lint", "success")); code != 200 {
		t.Fatalf("otro check: %d", code)
	}
	if code, _, _ := f.send("POST", base+"/changes/2/checks", ci, `{"name":"e2e","state":"error"}`); code != 200 {
		t.Fatalf("estado error: %d", code)
	}
	if code, _, _ := f.send("POST", base+"/changes/2/checks", ci, `{"name":"docs","state":"pending"}`); code != 200 {
		t.Fatalf("pendiente: %d", code)
	}

	// Lectura pública, ordenada por nombre y con cursor.
	code, obj, arr := f.send("GET", base+"/changes/2/checks", "", "")
	if code != 200 || len(arr) != 4 || slugs(arr, "name")[0] != "ci/build" || slugs(arr, "name")[3] != "lint" {
		t.Fatalf("lista pública: %d %v", code, obj)
	}
	if arr[0].(map[string]any)["state"] != "failure" {
		t.Fatalf("estado vigente: %v", arr[0])
	}
	_, obj, arr = f.send("GET", base+"/changes/2/checks?limit=3", "", "")
	next, _ := obj["next_cursor"].(string)
	if len(arr) != 3 || next == "" {
		t.Fatalf("primera página: %v", obj)
	}
	if _, _, arr = f.send("GET", base+"/changes/2/checks?limit=3&cursor="+next, "", ""); len(slugs(arr, "name")) != 1 {
		t.Fatalf("segunda página: %v", arr)
	}
	if _, _, arr = f.send("GET", base+"/changes/3/checks", "", ""); arr == nil || len(arr) != 0 {
		t.Fatalf("un cambio sin checks da lista vacía: %v", arr)
	}
	if code, _, _ := f.send("GET", base+"/changes/9/checks", "", ""); code != 404 {
		t.Fatalf("lista de un @N inexistente: %d", code)
	}

	// Historial de un check: dos reportes que cambiaron algo (el idéntico no cuenta), del primero al último; el nombre va escapado.
	code, obj, arr = f.send("GET", base+"/changes/2/checks/ci%2Fbuild/history", "", "")
	if code != 200 || len(arr) != 2 || arr[0].(map[string]any)["state"] != "pending" || arr[1].(map[string]any)["state"] != "failure" || arr[1].(map[string]any)["reported_by"] != "ana" {
		t.Fatalf("historial: %d %v", code, obj)
	}
	_, obj, arr = f.send("GET", base+"/changes/2/checks/ci%2Fbuild/history?limit=1", "", "")
	next, _ = obj["next_cursor"].(string)
	if len(arr) != 1 || next == "" || arr[0].(map[string]any)["state"] != "pending" {
		t.Fatalf("historial, primera página: %v", obj)
	}
	if _, _, arr = f.send("GET", base+"/changes/2/checks/ci%2Fbuild/history?limit=1&cursor="+next, "", ""); len(arr) != 1 || arr[0].(map[string]any)["state"] != "failure" {
		t.Fatalf("historial, segunda página: %v", arr)
	}
	if code, _, _ := f.send("GET", base+"/changes/2/checks/nadie/history", "", ""); code != 404 {
		t.Fatalf("historial de un check inexistente: %d", code)
	}
	if code, _, _ := f.send("GET", base+"/changes/9/checks/lint/history", "", ""); code != 404 {
		t.Fatalf("historial de un @N inexistente: %d", code)
	}

	// Un reporte enorme no se lee entero; uno sin sitio en el espacio se rechaza.
	if code, obj, _ := f.send("POST", base+"/changes/2/checks", ci, `{"name":"x","state":"success","salida":"`+strings.Repeat("a", 1<<20)+`"}`); code != 413 || errCode(obj) != "too_large" {
		t.Fatalf("enorme: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", base+"/changes/2/checks/a%00b/history", "", ""); code != 400 { // lo para antes la capa de texto no válido
		t.Fatalf("nombre con byte nulo: %d %v", code, obj)
	}
	for _, cur := range []string{"bm8", "MDE5MDAwMDAtMDAwMC03MDAwLTgwMDAtMDAwMDAwMDAwMDAw"} { // «no» y un id que no está
		if code, obj, _ := f.send("GET", base+"/changes/2/checks/ci%2Fbuild/history?cursor="+cur, "", ""); code != 400 || errCode(obj) != "invalid_cursor" {
			t.Fatalf("cursor %s: %d %v", cur, code, obj)
		}
	}
	svc.Room = func(context.Context, uuid.UUID, int64) error {
		return &quota.Exceeded{Resource: quota.StorageMB, Limit: 1, Used: 1, Add: 1}
	}
	if code, obj, _ := f.send("POST", base+"/changes/2/checks", ci, `{"name":"lleno","state":"success"}`); code != 402 || errCode(obj) != "quota_exceeded" {
		t.Fatalf("sin espacio: %d %v", code, obj)
	}
	svc.Room = nil

	// Resumen en el cambio y en la lista.
	want := map[string]float64{"total": 4, "success": 1, "failure": 2, "pending": 1}
	_, obj, _ = f.send("GET", base+"/changes/2", "", "")
	got, _ := obj["checks"].(map[string]any)
	for k, v := range want {
		if got[k] != v {
			t.Errorf("changes/2 checks.%s = %v, esperaba %v (%v)", k, got[k], v, got)
		}
	}
	_, _, arr = f.send("GET", base+"/changes", "", "")
	for _, c := range arr {
		m := c.(map[string]any)
		g := m["checks"].(map[string]any)
		if m["tx"].(float64) == 2 && g["total"].(float64) != 4 {
			t.Errorf("la lista trae el resumen de @2: %v", g)
		}
		if m["tx"].(float64) == 3 && g["total"].(float64) != 0 {
			t.Errorf("@3 sin checks: %v", g)
		}
	}

	// El webhook recibió los 5 reportes que cambiaron algo (el idéntico no cuenta; 4 nombres, uno actualizado).
	if n := r.count(); n != 5 {
		t.Errorf("entregas de check.reported: %d, esperaba 5", n)
	}
	var env struct {
		Type string
		Data map[string]any
	}
	if err := json.Unmarshal(r.body[len(r.body)-1], &env); err != nil || env.Type != "check.reported" || env.Data["name"] != "docs" || env.Data["state"] != "pending" || env.Data["tx"] != float64(2) {
		t.Errorf("cuerpo del webhook: %s", r.body[len(r.body)-1])
	}

	// Un proyecto privado no se revela: sin acceso 404 en lectura y escritura.
	if code, _, _ := f.send("GET", "/api/v1/projects/acme/cerrado/changes/1/checks", "", ""); code != 404 {
		t.Fatalf("lectura de privado sin token: %d", code)
	}
	if code, _, _ := f.send("POST", "/api/v1/projects/acme/cerrado/changes/1/checks", f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectChecks), body("x", "success")); code != 404 {
		t.Fatalf("escritura en privado sin acceso: %d", code)
	}
	// Un agente de la CI con token propio reporta cuando tiene rol de contribuidor, no antes.
	agent := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectChecks)
	if code, _, _ := f.send("POST", base+"/changes/3/checks", agent, body("agente", "success")); code != 403 {
		t.Fatalf("agente sin rol de contribuidor: %d", code)
	}
	if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	code, obj, _ = f.send("POST", base+"/changes/3/checks", agent, body("agente", "success"))
	if code != 200 || obj["reported_by"].(map[string]any)["kind"] != "agent" || obj["reported_by"].(map[string]any)["handle"] != "claude-ana" {
		t.Fatalf("agente contribuidor: %d %v", code, obj)
	}
}
