package api_test

import (
	"testing"

	"jighub/internal/authz"
)

func TestIssuePinnedAPI(t *testing.T) {
	f := setup(t)
	f.withIssues()
	base := "/api/v1/projects/acme/abierto"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	reader := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)

	for _, title := range []string{"Uno", "Dos", "Tres", "Cuatro"} {
		if code, obj, _ := f.send("POST", base+"/issues", maint, `{"title":"`+title+`"}`); code != 201 || obj["pinned"] != false {
			t.Fatalf("crear %s: %d %v", title, code, obj)
		}
	}
	if code, _, _ := f.send("PATCH", base+"/issues/1", reader, `{"pinned":true}`); code != 403 {
		t.Fatalf("fijar sin triaje: %d", code)
	}
	for _, n := range []string{"1", "2", "3"} {
		if code, obj, _ := f.send("PATCH", base+"/issues/"+n, maint, `{"pinned":true}`); code != 200 || obj["pinned"] != true {
			t.Fatalf("fijar #%s: %d %v", n, code, obj)
		}
	}
	if code, obj, _ := f.send("PATCH", base+"/issues/4", maint, `{"pinned":true}`); code != 409 || errCode(obj) != "conflict" {
		t.Fatalf("el cuarto fijado: %d %v", code, obj)
	}
	// La lista por defecto trae los fijados primero y el detalle lleva el campo.
	code, _, arr := f.send("GET", base+"/issues", "", "")
	if code != 200 || len(arr) != 4 || arr[0].(map[string]any)["pinned"] != true || arr[3].(map[string]any)["pinned"] != false {
		t.Fatalf("lista con fijados: %d %v", code, arr)
	}
	if code, obj, _ := f.send("GET", base+"/issues/2", "", ""); code != 200 || obj["pinned"] != true {
		t.Fatalf("detalle: %d %v", code, obj)
	}
	// Desfijar, y cerrar un fijado lo desfija.
	if code, obj, _ := f.send("PATCH", base+"/issues/1", maint, `{"pinned":false}`); code != 200 || obj["pinned"] != false {
		t.Fatalf("desfijar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", base+"/issues/2", maint, `{"state":"closed"}`); code != 200 || obj["pinned"] != false {
		t.Fatalf("cerrar un fijado: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", base+"/issues/2", maint, `{"pinned":true}`); code != 409 {
		t.Fatalf("fijar un cerrado: %d %v", code, obj)
	}
}

func TestIssueReactionsAndSubscriptionAPI(t *testing.T) {
	f := setup(t)
	f.withIssues()
	base := "/api/v1/projects/acme/abierto"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	reader := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	readOnly := f.token(t, f.beto, f.beto, authz.ProjectRead)

	if code, _, _ := f.send("POST", base+"/issues", maint, `{"title":"El login falla","body":"Pasa siempre"}`); code != 201 {
		t.Fatalf("crear: %d", code)
	}
	if code, _, _ := f.send("POST", base+"/issues/1/comments", maint, `{"body":"Lo miro"}`); code != 201 {
		t.Fatalf("comentar: %d", code)
	}
	_, detail, _ := f.send("GET", base+"/issues/1", "", "")
	cid := detail["thread"].([]any)[0].(map[string]any)["id"].(string)

	// Reacciones: sin token 401, solo lectura 403, un emoji desconocido 422.
	if code, _, _ := f.send("POST", base+"/issues/1/reactions", "", `{"emoji":"+1"}`); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	if code, _, _ := f.send("POST", base+"/issues/1/reactions", readOnly, `{"emoji":"+1"}`); code != 403 {
		t.Fatalf("solo lectura: %d", code)
	}
	if code, obj, _ := f.send("POST", base+"/issues/1/reactions", reader, `{"emoji":"pizza"}`); code != 422 {
		t.Fatalf("emoji desconocido: %d %v", code, obj)
	}
	if code, _, _ := f.send("POST", base+"/issues/1/reactions", reader, `{"emoji":"+1","comment_id":"no-es-un-uuid"}`); code != 422 {
		t.Fatalf("comment_id mal formado: %d", code)
	}
	if code, _, _ := f.send("POST", base+"/issues/1/reactions", reader, `{"emoji":"+1","comment_id":"3f1c2c52-6a11-4c1e-9d0a-0d2a9d3f2a11"}`); code != 404 {
		t.Fatalf("comentario que no existe: %d", code)
	}
	// A la descripción: idempotente.
	code, obj, _ := f.send("POST", base+"/issues/1/reactions", reader, `{"emoji":"+1"}`)
	if rs, _ := obj["reactions"].([]any); code != 200 || obj["reacted"] != true || obj["changed"] != true || len(rs) != 1 || rs[0].(map[string]any)["count"].(float64) != 1 {
		t.Fatalf("reaccionar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/issues/1/reactions", reader, `{"emoji":"+1"}`); code != 200 || obj["changed"] != false || obj["reacted"] != true {
		t.Fatalf("repetir no la quita: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/issues/1/reactions", maint, `{"emoji":"+1"}`); code != 200 || obj["reactions"].([]any)[0].(map[string]any)["count"].(float64) != 2 {
		t.Fatalf("dos personas: %d %v", code, obj)
	}
	// A un comentario del hilo, y quitarla.
	if code, obj, _ := f.send("POST", base+"/issues/1/reactions", reader, `{"emoji":"cohete","comment_id":"`+cid+`"}`); code != 200 || obj["comment_id"] != cid || obj["reacted"] != true {
		t.Fatalf("reaccionar a un comentario: %d %v", code, obj)
	}
	if code, obj, _ := f.send("DELETE", base+"/issues/1/reactions?emoji=cohete&comment_id="+cid, reader, ""); code != 200 || obj["reacted"] != false || obj["changed"] != true || len(obj["reactions"].([]any)) != 0 {
		t.Fatalf("quitar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("DELETE", base+"/issues/1/reactions?emoji=cohete&comment_id="+cid, reader, ""); code != 200 || obj["changed"] != false {
		t.Fatalf("quitar otra vez no falla: %d %v", code, obj)
	}
	if code, _, _ := f.send("DELETE", base+"/issues/1/reactions", reader, ""); code != 422 {
		t.Fatalf("quitar sin emoji: %d", code)
	}

	// Suscripción: ana la tiene por abrirlo; beto no tiene nada hasta que la pide.
	if code, obj, _ := f.send("GET", base+"/issues/1", maint, ""); code != 200 || obj["subscription"] != "subscribed" {
		t.Fatalf("quien abre queda suscrito: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", base+"/issues/1", reader, ""); code != 200 || obj["subscription"] != nil {
		t.Fatalf("beto no sigue nada: %d %v", code, obj)
	}
	if code, _, _ := f.send("PUT", base+"/issues/1/subscription", "", ""); code != 401 {
		t.Fatalf("suscribir sin token: %d", code)
	}
	if code, obj, _ := f.send("PUT", base+"/issues/1/subscription", readOnly, ""); code != 200 || obj["state"] != "subscribed" {
		t.Fatalf("suscribir con solo lectura y cuerpo vacío: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", base+"/issues/1/subscription", reader, `{"state":"muted"}`); code != 200 || obj["state"] != "muted" {
		t.Fatalf("silenciar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", base+"/issues/1", reader, ""); code != 200 || obj["subscription"] != "muted" {
		t.Fatalf("detalle silenciado: %d %v", code, obj)
	}
	if code, _, _ := f.send("PUT", base+"/issues/1/subscription", reader, `{"state":"casi"}`); code != 422 {
		t.Fatalf("estado desconocido: %d", code)
	}
	if code, _, _ := f.send("PUT", base+"/issues/1/subscription", reader, `{`); code != 400 {
		t.Fatalf("JSON roto: %d", code)
	}
	if code, _, _ := f.send("PUT", base+"/issues/9/subscription", reader, ""); code != 404 {
		t.Fatalf("issue que no existe: %d", code)
	}
	for i := 0; i < 2; i++ { // idempotente
		if code, _, _ := f.send("DELETE", base+"/issues/1/subscription", reader, ""); code != 204 {
			t.Fatalf("quitar: %d", code)
		}
	}
	if code, obj, _ := f.send("GET", base+"/issues/1", reader, ""); code != 200 || obj["subscription"] != nil {
		t.Fatalf("tras quitar: %d %v", code, obj)
	}
	// Un proyecto privado sin acceso no se revela.
	if code, _, _ := f.send("PUT", "/api/v1/projects/acme/cerrado/issues/1/subscription", reader, ""); code != 404 {
		t.Fatalf("privado: %d", code)
	}
}
