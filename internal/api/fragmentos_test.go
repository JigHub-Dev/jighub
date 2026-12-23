package api_test

import (
	"errors"
	"strings"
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

// Lo que borra un agente va a la papelera y se recupera; no elimina para siempre ni toca lo que no es suyo.
func TestFragmentosPapelera(t *testing.T) {
	f := setup(t)
	f.a.SetFragments(fragmentos.New(f.pool), nil)
	const route = "/api/v1/fragments"
	ana := f.token(t, f.ana, f.ana, authz.UserSnippets)
	beto := f.token(t, f.beto, f.beto, authz.UserSnippets)
	bot := f.token(t, f.bot, f.ana, authz.UserSnippets)
	botRead := f.token(t, f.bot, f.ana, authz.UserRead)
	create := func(tok string) string {
		t.Helper()
		code, obj, _ := f.send("POST", route, tok, `{"files":[{"content":"x"}]}`)
		if code != 201 {
			t.Fatalf("crear: %d %v", code, obj)
		}
		return route + "/" + obj["key"].(string)
	}
	mine, hers := create(bot), create(ana)

	// Sin permiso, o sobre lo que no creó (de su responsable o de otro dueño), no.
	for _, c := range []struct{ method, at, tok string }{
		{"DELETE", mine, botRead}, {"DELETE", mine, beto}, {"DELETE", hers, bot}, {"POST", mine + "/restore", botRead},
	} {
		if code, obj, _ := f.send(c.method, c.at, c.tok, ""); code != 403 {
			t.Fatalf("%s %s: %d %v", c.method, c.at, code, obj)
		}
	}
	if code, _, _ := f.send("DELETE", mine, bot, ""); code != 204 {
		t.Fatalf("a la papelera: %d", code)
	}
	if code, _, _ := f.send("GET", mine, bot, ""); code != 404 {
		t.Fatalf("en la papelera no se ve: %d", code)
	}
	if code, _, arr := f.send("GET", route+"?trashed=true", bot, ""); code != 200 || len(arr) != 1 {
		t.Fatalf("papelera: %d %v", code, arr)
	}
	if code, _, _ := f.send("POST", mine+"/restore", beto, ""); code != 404 {
		t.Fatalf("otro dueño no recupera: %d", code)
	}
	if code, obj, _ := f.send("POST", mine+"/restore", bot, ""); code != 200 {
		t.Fatalf("recuperar: %d %v", code, obj)
	}
	// Lo que mandó una persona no lo devuelve su agente.
	if code, _, _ := f.send("DELETE", mine+"?trash=true", ana, ""); code != 204 {
		t.Fatalf("la persona a la papelera: %d", code)
	}
	if code, _, _ := f.send("POST", mine+"/restore", bot, ""); code != 404 {
		t.Fatalf("el agente no deshace a la persona: %d", code)
	}
	// La persona sí elimina de verdad lo que está en la papelera.
	if code, _, _ := f.send("DELETE", mine, ana, ""); code != 204 {
		t.Fatalf("eliminar: %d", code)
	}
	if code, _, arr := f.send("GET", route+"?trashed=true", ana, ""); code != 200 || len(arr) != 0 {
		t.Fatalf("no queda: %d %v", code, arr)
	}

	// Un comentario se elimina de verdad: un agente no, ni el suyo.
	code, obj, _ := f.send("POST", hers+"/comments", bot, `{"body":"visto"}`)
	if code != 201 {
		t.Fatalf("comentar: %d %v", code, obj)
	}
	if code, _, _ := f.send("DELETE", hers+"/comments/"+obj["id"].(string), bot, ""); code != 403 {
		t.Fatalf("un agente no elimina comentarios: %d", code)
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

// `q` mira la descripción, los nombres y el contenido, y solo dentro de lo que la lista ya enseña a quien pide.
func TestFragmentosBuscarTextoAPI(t *testing.T) {
	f := setup(t)
	f.a.SetFragments(fragmentos.New(f.pool), nil)
	const route = "/api/v1/fragments"
	const public = "/api/v1/users/ana/fragments"
	ana := f.token(t, f.ana, f.ana, authz.UserSnippets)
	beto := f.token(t, f.beto, f.beto, authz.UserSnippets)
	for _, body := range []string{
		`{"description":"informe zzdesc","files":[{"name":"a.md","content":"uno"}]}`,
		`{"visibility":"publico","files":[{"name":"zznombre.log","content":"dos"}]}`,
		`{"visibility":"privado","files":[{"name":"b.txt","content":"la ZZClave privada"}]}`,
	} {
		if code, obj, _ := f.send("POST", route, ana, body); code != 201 {
			t.Fatalf("crear: %d %v", code, obj)
		}
	}
	for _, c := range []struct {
		path, token string
		want        int
	}{
		{route + "?q=zzdesc", ana, 1},
		{route + "?q=zznombre", ana, 1},
		{route + "?q=zzclave", ana, 1},
		{route + "?q=no-esta", ana, 0},
		{route + "?q=zzclave", beto, 0},
		{public + "?q=zznombre", "", 1},
		{public + "?q=zzdesc", beto, 0},
		{public + "?q=zzclave", beto, 0},
	} {
		if code, _, arr := f.send("GET", c.path, c.token, ""); code != 200 || len(arr) != c.want {
			t.Errorf("%s: %d %v", c.path, code, arr)
		}
	}
	if code, obj, _ := f.send("GET", route+"?q="+strings.Repeat("a", fragmentos.MaxSearch+1), ana, ""); code != 422 {
		t.Errorf("demasiado largo: %d %v", code, obj)
	}
}
