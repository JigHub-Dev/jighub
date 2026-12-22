package api_test

import (
	"strconv"
	"strings"
	"testing"

	"jighub/internal/authz"
)

func TestSavedRepliesAPI(t *testing.T) {
	f := setup(t)
	const route = "/api/v1/user/saved-replies"
	ana := f.token(t, f.ana, f.ana, authz.UserReplies)
	beto := f.token(t, f.beto, f.beto, authz.UserReplies)
	readOnly := f.token(t, f.ana, f.ana, authz.UserRead, authz.ProjectRead)
	agent := f.token(t, f.bot, f.ana, authz.UserReplies)

	// Sin token, 401; con un token sin el permiso, 403; un agente, aunque lleve el permiso, 403.
	if code, _, _ := f.send("GET", route, "", ""); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	for name, tok := range map[string]string{"sin permiso": readOnly, "agente": agent} {
		if code, obj, _ := f.send("GET", route, tok, ""); code != 403 || errCode(obj) != "forbidden" {
			t.Fatalf("%s: %d %v", name, code, obj)
		}
		if code, _, _ := f.send("POST", route, tok, `{"title":"x","body":"y"}`); code != 403 {
			t.Fatalf("crear %s: %d", name, code)
		}
	}

	// Crear, listar, cambiar, borrar.
	if code, obj, arr := f.send("GET", route, ana, ""); code != 200 || len(arr) != 0 || obj["next_cursor"] != nil {
		t.Fatalf("lista vacía: %d %v", code, obj)
	}
	code, obj, _ := f.send("POST", route, ana, `{"title":"Pedir más datos","body":"¿Qué versión usas?\n¿Cómo lo reproduces?"}`)
	if code != 201 || obj["title"] != "Pedir más datos" || obj["body"] != "¿Qué versión usas?\n¿Cómo lo reproduces?" || obj["id"] == "" {
		t.Fatalf("crear: %d %v", code, obj)
	}
	id := obj["id"].(string)
	if code, obj, _ := f.send("POST", route, ana, `{"title":"Pedir más datos","body":"otro"}`); code != 409 || errCode(obj) != "conflict" {
		t.Fatalf("título repetido: %d %v", code, obj)
	}
	for _, bad := range []string{`{"title":"","body":"x"}`, `{"title":"x","body":""}`, `{"title":"x"}`, `{"body":"x"}`, `{"title":"x","body":"` + strings.Repeat("a", 4001) + `"}`} {
		if code, obj, _ := f.send("POST", route, ana, bad); code != 422 || errCode(obj) != "invalid" {
			t.Fatalf("inválida %.40s: %d %v", bad, code, obj)
		}
	}
	if code, obj, _ := f.send("POST", route, ana, `{"title":"x","body":"y","user_id":"z"}`); code != 400 {
		t.Fatalf("campo desconocido: %d %v", code, obj)
	}

	// PATCH cambia solo lo que se manda.
	code, obj, _ = f.send("PATCH", route+"/"+id, ana, `{"body":"Solo cambia el texto"}`)
	if code != 200 || obj["title"] != "Pedir más datos" || obj["body"] != "Solo cambia el texto" {
		t.Fatalf("patch: %d %v", code, obj)
	}
	if code, obj, _ = f.send("PATCH", route+"/"+id, ana, `{"title":""}`); code != 422 {
		t.Fatalf("patch con título vacío: %d %v", code, obj)
	}

	// Lo de otra persona no existe para Beto.
	if code, _, arr := f.send("GET", route, beto, ""); code != 200 || len(arr) != 0 {
		t.Fatalf("Beto no ve las de Ana: %d %v", code, arr)
	}
	if code, _, _ := f.send("PATCH", route+"/"+id, beto, `{"body":"mía"}`); code != 404 {
		t.Fatalf("patch ajeno: %d", code)
	}
	if code, _, _ := f.send("DELETE", route+"/"+id, beto, ""); code != 404 {
		t.Fatalf("borrar ajeno: %d", code)
	}
	if code, _, _ := f.send("PATCH", route+"/no-es-un-uuid", ana, `{"body":"x"}`); code != 404 {
		t.Fatalf("id raro: %d", code)
	}

	if code, _, _ := f.send("DELETE", route+"/"+id, ana, ""); code != 204 {
		t.Fatalf("borrar: %d", code)
	}
	if code, _, _ := f.send("DELETE", route+"/"+id, ana, ""); code != 404 {
		t.Fatalf("borrar dos veces: %d", code)
	}
}

func TestSavedRepliesAPILimitAndPages(t *testing.T) {
	f := setup(t)
	const route = "/api/v1/user/saved-replies"
	ana := f.token(t, f.ana, f.ana, authz.UserReplies)
	for i := 1; i <= 50; i++ {
		n := strconv.Itoa(i)
		if code, obj, _ := f.send("POST", route, ana, `{"title":"Respuesta `+n+`","body":"texto `+n+`"}`); code != 201 {
			t.Fatalf("la %d cabe: %d %v", i, code, obj)
		}
	}
	if code, obj, _ := f.send("POST", route, ana, `{"title":"Una más","body":"x"}`); code != 409 || errCode(obj) != "conflict" {
		t.Fatalf("la 51: %d %v", code, obj)
	}
	code, obj, arr := f.send("GET", route+"?limit=20", ana, "")
	if code != 200 || len(arr) != 20 || obj["next_cursor"] == nil {
		t.Fatalf("página: %d %d %v", code, len(arr), obj["next_cursor"])
	}
	seen := map[string]bool{}
	cursor := ""
	for pages := 0; pages < 10; pages++ {
		_, obj, arr = f.send("GET", route+"?limit=20"+cursor, ana, "")
		for _, x := range arr {
			seen[x.(map[string]any)["id"].(string)] = true
		}
		next, _ := obj["next_cursor"].(string)
		if next == "" {
			break
		}
		cursor = "&cursor=" + next
	}
	if len(seen) != 50 {
		t.Fatalf("recorridas %d de 50", len(seen))
	}
}
