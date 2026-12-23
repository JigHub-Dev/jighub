package api_test

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
)

func (f *fixture) withIssues() {
	c := conv.New(f.pool, f.q)
	// La web registra en este mismo servicio la conversación de las discusiones (discussionKind), que la API usa al abrirlas.
	c.Register(conv.Kind{Name: "discussion", Label: "discusión", Subscribable: true,
		Ref: func(k string) string { return "#" + k }, Path: func(k string) string { return "/discusiones/" + k }})
	l := labels.New(f.q, c)
	f.a.SetIssues(api.IssueTools{Issues: issues.New(f.pool, f.q, c, l), Conv: c, Labels: l})
}

func (f *fixture) send(method, path, token, body string) (int, map[string]any, []any) {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = "198.51.100.3:5555"
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	var obj map[string]any
	var arr []any
	_ = json.Unmarshal(w.Body.Bytes(), &obj)
	arr, _ = obj["data"].([]any) // las listas vienen como {data, next_cursor} o, enteras, como {data}
	return w.Code, obj, arr
}

func TestIssuesAPI(t *testing.T) {
	f := setup(t)
	f.withIssues()
	base := "/api/v1/projects/acme/abierto"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	// Beto contribuye a la organización: puede abrir y comentar, pero no hacer triaje en un proyecto donde solo comenta.
	reader := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)

	// sin token solo se lee; con token de solo lectura no se crea
	if code, _, _ := f.send("POST", base+"/issues", "", `{"title":"x"}`); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	if code, _, _ := f.send("GET", base+"/issue-types", "", ""); code != 401 {
		t.Fatalf("los tipos son de quien mantiene: sin token, 401 y no «tu token no lo permite»: %d", code)
	}
	code, obj, _ := f.send("POST", base+"/issues", maint, `{"title":"  El login falla ","body":"Pasa con @beto","labels":[],"assignees":["ana"]}`)
	if code != 201 || obj["number"].(float64) != 1 || obj["title"] != "El login falla" {
		t.Fatalf("crear: %d %v", code, obj)
	}
	if a := obj["assignees"].([]any); len(a) != 1 || a[0].(map[string]any)["handle"] != "ana" {
		t.Fatalf("asignados: %v", obj["assignees"])
	}
	// beto abre uno propio, pero no puede poner asignados
	if code, _, _ := f.send("POST", base+"/issues", reader, `{"title":"Idea","kind":"idea","assignees":["ana"]}`); code != 403 {
		t.Fatalf("asignar sin triaje debe ser 403: %d", code)
	}
	if code, obj, _ := f.send("POST", base+"/issues", reader, `{"title":"Idea","kind":"idea"}`); code != 201 || obj["kind"] != "idea" {
		t.Fatalf("beto abre: %d %v", code, obj)
	}
	// lista: filtros por q, y el anónimo la lee
	code, _, arr := f.send("GET", base+"/issues?q=kind:idea", "", "")
	if code != 200 || len(arr) != 0 {
		t.Fatalf("tipo: se espera ninguno con la sintaxis en español? %d %v", code, arr)
	}
	code, _, arr = f.send("GET", base+"/issues?q=tipo:idea", "", "")
	if code != 200 || len(arr) != 1 {
		t.Fatalf("tipo:idea: %d %v", code, arr)
	}
	// beto cierra el suyo (#2) pero no el ajeno (#1)
	if code, obj, _ := f.send("PATCH", base+"/issues/2", reader, `{"state":"closed","state_reason":"not_planned"}`); code != 200 || obj["state"] != "closed" || obj["state_reason"] != "not_planned" {
		t.Fatalf("cerrar lo propio: %d %v", code, obj)
	}
	if code, _, _ := f.send("PATCH", base+"/issues/1", reader, `{"state":"closed"}`); code != 403 {
		t.Fatalf("cerrar lo ajeno sin triaje: %d", code)
	}
	// triaje: duplicado necesita original; bloqueo impide comentar a quien no tiene triaje
	if code, obj, _ := f.send("PATCH", base+"/issues/1", maint, `{"state":"closed","state_reason":"duplicate"}`); code != 422 {
		t.Fatalf("duplicado sin original: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", base+"/issues/1", maint, `{"locked":true,"lock_reason":"ruido"}`); code != 200 || obj["locked"] != true {
		t.Fatalf("bloquear: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/issues/1/comments", reader, `{"body":"hola"}`); code != 403 || errCode(obj) != "locked" {
		t.Fatalf("comentar bloqueado: %d %v", code, obj)
	}
	if code, _, _ := f.send("POST", base+"/issues/1/comments", maint, `{"body":"Lo miro, ver #2"}`); code != 201 {
		t.Fatalf("comentar con triaje: %d", code)
	}
	code, obj, _ = f.send("GET", base+"/issues/1", "", "")
	if code != 200 || obj["body"] != "Pasa con @beto" || len(obj["thread"].([]any)) != 1 {
		t.Fatalf("detalle: %d %v", code, obj)
	}
	// hitos
	if code, _, _ := f.send("POST", base+"/milestones", reader, `{"title":"v1"}`); code != 403 {
		t.Fatalf("hito sin triaje: %d", code)
	}
	code, obj, _ = f.send("POST", base+"/milestones", maint, `{"title":"v1","due_on":"2027-01-31"}`)
	if code != 201 || obj["due_on"] != "2027-01-31" {
		t.Fatalf("hito: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", base+"/issues/1", maint, `{"milestone":"V1","labels":[]}`); code != 200 || obj["milestone"] != "v1" {
		t.Fatalf("poner hito: %d %v", code, obj)
	}
	code, _, arr = f.send("GET", base+"/milestones", "", "")
	if code != 200 || len(arr) != 1 || arr[0].(map[string]any)["open_issues"].(float64) != 1 {
		t.Fatalf("hitos: %d %v", code, arr)
	}
	// un hito con sus issues: lo lee cualquiera que lea el proyecto
	id := arr[0].(map[string]any)["id"].(string)
	code, obj, _ = f.send("GET", base+"/milestones/"+id, "", "")
	if code != 200 || obj["pages"].(float64) != 1 || len(obj["issues"].([]any)) != 1 || len(obj["chart"].([]any)) < 2 {
		t.Fatalf("hito con sus issues: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", base+"/milestones/"+id+"?state=closed", "", ""); code != 200 || len(obj["issues"].([]any)) != 0 {
		t.Fatalf("cerradas del hito: %d %v", code, obj)
	}
	if code, _, _ := f.send("GET", "/api/v1/projects/acme/cerrado/milestones/"+id, reader, ""); code != 404 {
		t.Fatalf("el hito de un proyecto sin acceso: %d", code)
	}
	// un proyecto privado no se revela, tampoco por sus issues
	if code, _, _ := f.send("GET", "/api/v1/projects/acme/cerrado/issues", "", ""); code != 404 {
		t.Fatalf("privado: %d", code)
	}
	if code, _, _ := f.send("GET", "/api/v1/projects/acme/cerrado/issues", reader, ""); code != 404 {
		t.Fatalf("privado con token sin acceso: %d", code)
	}
}
