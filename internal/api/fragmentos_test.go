package api_test

import (
	"errors"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/fragmentos"
)

func TestFragmentosAPI(t *testing.T) {
	f := setup(t)
	f.a.SetFragments(fragmentos.New(f.pool), nil)
	const route = "/api/v1/fragments"
	ana := f.token(t, f.ana, f.ana, authz.UserSnippets)
	beto := f.token(t, f.beto, f.beto, authz.UserSnippets)
	bot := f.token(t, f.bot, f.ana, authz.UserSnippets)
	readOnly := f.token(t, f.ana, f.ana, authz.UserRead)

	// Sin token, 401; sin el permiso, 403.
	if code, _, _ := f.send("POST", route, "", `{}`); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	if code, obj, _ := f.send("POST", route, readOnly, `{"files":[{"content":"x"}]}`); code != 403 || errCode(obj) != "forbidden" {
		t.Fatalf("sin permiso: %d %v", code, obj)
	}

	// Un agente deja un resultado en el espacio de su responsable y no publica.
	if code, _, _ := f.send("POST", route, bot, `{"visibility":"publico","files":[{"name":"a.md","content":"x"}]}`); code != 403 {
		t.Fatalf("un agente no publica: %d", code)
	}
	code, obj, _ := f.send("POST", route, bot, `{"description":"informe","files":[{"name":"a.md","content":"# hola"}]}`)
	if code != 201 || obj["visibility"] != "secreto" || obj["owner"] != "ana" || obj["agent"] != true {
		t.Fatalf("crear: %d %v", code, obj)
	}
	key := obj["key"].(string)
	one := route + "/" + key

	// Un secreto se lee con su dirección, también sin token; la lista es solo de quien la pide.
	if code, obj, _ := f.send("GET", one, "", ""); code != 200 || obj["url"] != "https://hub.example.com/fragmentos/"+key {
		t.Fatalf("leer: %d %v", code, obj)
	}
	if code, _, arr := f.send("GET", route, ana, ""); code != 200 || len(arr) != 1 {
		t.Fatalf("lista de ana: %d %v", code, arr)
	}
	if code, _, arr := f.send("GET", route, beto, ""); code != 200 || len(arr) != 0 {
		t.Fatalf("lista de beto: %d %v", code, arr)
	}

	// Cambiar: PATCH conserva lo que no se manda y no pisa una versión vieja.
	code, obj, _ = f.send("PATCH", one, ana, `{"files":[{"name":"a.md","content":"dos"}]}`)
	if code != 200 || obj["description"] != "informe" || obj["revision"].(float64) != 2 {
		t.Fatalf("patch: %d %v", code, obj)
	}
	if code, _, _ := f.send("PATCH", one, ana, `{"base_revision":1,"description":"tarde"}`); code != 409 {
		t.Fatalf("versión vieja: %d", code)
	}
	if code, _, _ := f.send("PATCH", one, beto, `{"description":"mía"}`); code != 403 {
		t.Fatalf("ajeno: %d", code)
	}
	if code, _, arr := f.send("GET", one+"/versions", ana, ""); code != 200 || len(arr) != 2 {
		t.Fatalf("historia: %d %v", code, arr)
	}
	if code, obj, _ := f.send("GET", one+"/versions/1", "", ""); code != 200 || obj["files"].([]any)[0].(map[string]any)["content"] != "# hola" {
		t.Fatalf("versión 1: %d %v", code, obj)
	}

	// Comentar y copiar.
	code, obj, _ = f.send("POST", one+"/comments", beto, `{"body":"visto"}`)
	if code != 201 {
		t.Fatalf("comentar: %d %v", code, obj)
	}
	comment := obj["id"].(string)
	if code, _, _ := f.send("DELETE", one+"/comments/"+comment, bot, ""); code != 403 {
		t.Fatalf("un agente no borra comentarios ajenos: %d", code)
	}
	if code, _, _ := f.send("DELETE", one+"/comments/"+comment, ana, ""); code != 204 {
		t.Fatalf("la dueña borra: %d", code)
	}
	if code, obj, _ := f.send("POST", one+"/copy", beto, ""); code != 201 || obj["copied_from"] != "ana" || obj["owner"] != "beto" {
		t.Fatalf("copiar: %d %v", code, obj)
	}

	// Privado: como lo que no existe. Público: en la lista del perfil.
	if code, _, _ := f.send("PATCH", one, ana, `{"visibility":"privado"}`); code != 200 {
		t.Fatalf("privado: %d", code)
	}
	for _, tok := range []string{"", beto, readOnly} {
		if code, _, _ := f.send("GET", one, tok, ""); code != 404 {
			t.Fatalf("un privado no se ve: %d", code)
		}
	}
	if code, _, _ := f.send("PATCH", one, ana, `{"visibility":"publico"}`); code != 200 {
		t.Fatalf("publicar: %d", code)
	}
	if code, _, arr := f.send("GET", "/api/v1/users/ana/fragments", "", ""); code != 200 || len(arr) != 1 {
		t.Fatalf("perfil: %d %v", code, arr)
	}

	if code, _, _ := f.send("DELETE", one, ana, ""); code != 204 {
		t.Fatalf("borrar: %d", code)
	}
	if code, _, _ := f.send("GET", one, ana, ""); code != 404 {
		t.Fatalf("borrado: %d", code)
	}
}

// La lista se lee por páginas y sin el contenido; con una dirección que no está en ella, el cursor no vale.
func TestFragmentosListaPaginaSinContenido(t *testing.T) {
	f := setup(t)
	f.a.SetFragments(fragmentos.New(f.pool), nil)
	ana := f.token(t, f.ana, f.ana, authz.UserSnippets)
	for _, name := range []string{"uno", "dos", "tres"} {
		if code, obj, _ := f.send("POST", "/api/v1/fragments", ana, `{"visibility":"publico","files":[{"name":"`+name+`","content":"SECRETO-LARGO"}]}`); code != 201 {
			t.Fatalf("crear: %d %v", code, obj)
		}
	}
	const route = "/api/v1/users/ana/fragments"
	var seen []string
	next := route + "?limit=2"
	for range 3 {
		code, obj, arr, _ := f.get(next, "")
		if code != 200 || len(arr) > 2 {
			t.Fatalf("página: %d %v", code, obj)
		}
		for _, v := range arr {
			file := v.(map[string]any)["files"].([]any)[0].(map[string]any)
			if _, has := file["content"]; has || file["size"].(float64) != 13 {
				t.Fatalf("la lista lleva nombre y tamaño, no el contenido: %v", file)
			}
			seen = append(seen, file["name"].(string))
		}
		c, more := obj["next_cursor"].(string)
		if !more {
			break
		}
		next = route + "?limit=2&cursor=" + c
	}
	if len(seen) != 3 || seen[0] != "tres" || seen[2] != "uno" {
		t.Fatalf("todas, la más reciente primero y sin repetir: %v", seen)
	}
}

// Borrar no devuelve el cupo por hora.
func TestFragmentosRitmoNoBajaAlBorrar(t *testing.T) {
	f := setup(t)
	svc := fragmentos.New(f.pool)
	svc.PerHour = 2
	f.a.SetFragments(svc, nil)
	ana := f.token(t, f.ana, f.ana, authz.UserSnippets)
	for range 2 {
		code, obj, _ := f.send("POST", "/api/v1/fragments", ana, `{"files":[{"content":"x"}]}`)
		if code != 201 {
			t.Fatalf("crear: %d %v", code, obj)
		}
		if code, _, _ := f.send("DELETE", "/api/v1/fragments/"+obj["key"].(string), ana, ""); code != 204 {
			t.Fatalf("borrar: %d", code)
		}
	}
	if code, obj, _ := f.send("POST", "/api/v1/fragments", ana, `{"files":[{"content":"x"}]}`); code != 429 || errCode(obj) != "rate_limited" {
		t.Fatalf("la tercera espera: %d %v", code, obj)
	}
}

// Cambiar solo la visibilidad sube la revisión sin crear otra versión, y un agente no puede ampliarla.
func TestFragmentosVisibilidadSubeRevision(t *testing.T) {
	f := setup(t)
	f.a.SetFragments(fragmentos.New(f.pool), nil)
	ana := f.token(t, f.ana, f.ana, authz.UserSnippets)
	code, obj, _ := f.send("POST", "/api/v1/fragments", ana, `{"visibility":"secreto","files":[{"content":"x"}]}`)
	if code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	at := "/api/v1/fragments/" + obj["key"].(string)
	if code, obj, _ = f.send("PATCH", at, ana, `{"visibility":"privado"}`); code != 200 || obj["revision"].(float64) != 2 {
		t.Fatalf("visibilidad: %d %v", code, obj)
	}
	for _, rev := range []string{"1", "2"} {
		if code, obj, _, _ := f.get(at+"/versions/"+rev, ana); code != 200 {
			t.Errorf("versión %s: %d %v", rev, code, obj)
		}
	}
	svc := fragmentos.New(f.pool)
	agent := fragmentos.Who{Person: f.ana.ID, Account: f.ana.ID, Agent: true}
	if _, err := svc.Update(t.Context(), agent, obj["key"].(string), 0, fragmentos.Input{Visibility: fragmentos.Secret, Files: []fragmentos.File{{Name: "a", Content: "x"}}}); !errors.Is(err, fragmentos.ErrAgentWiden) {
		t.Errorf("un agente no amplía: %v", err)
	}
}
