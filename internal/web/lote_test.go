package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

type loteJSON struct {
	Threads []struct {
		ID       string `json:"id"`
		Pending  bool   `json:"pending"`
		Comments []struct {
			HTML    string `json:"html"`
			Pending bool   `json:"pending"`
			CanEdit bool   `json:"canEdit"`
		} `json:"comments"`
	} `json:"threads"`
	Batch     bool `json:"batch"`
	Pending   int  `json:"pending"`
	CanReview bool `json:"canReview"`
}

func loteState(t *testing.T, e *env, base string) loteJSON {
	t.Helper()
	w := e.get(t, base+"/comentarios.json")
	if w.Code != http.StatusOK {
		t.Fatalf("comentarios.json: %d", w.Code)
	}
	var j loteJSON
	if err := json.Unmarshal([]byte(body(w)), &j); err != nil {
		t.Fatal(err)
	}
	return j
}

func TestBatchReviewOnAChange(t *testing.T) {
	e := newEnv(t)
	e.login(t) // ana, dueña
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: beto.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	b := *e
	b.cookie = e.loginAs(t, "beto")
	base := "/equipo/jig/cambio/2"

	// Ana empieza una revisión: el comentario por línea queda pendiente.
	w := e.post(t, base+"/comentarios", nil, map[string]string{"json": `{"body":"secreto pendiente @beto","path":"a.go","side":"new","line":1,"pending":true}`})
	created := body(w) // el cuerpo de la respuesta se lee una sola vez
	if w.Code != http.StatusCreated || !strings.Contains(created, `"pending":true`) {
		t.Fatalf("pendiente: %d %s", w.Code, created)
	}
	var th struct{ ID string }
	if err := json.Unmarshal([]byte(created), &th); err != nil || th.ID == "" {
		t.Fatalf("sin id del hilo pendiente: %v %s", err, created)
	}

	own := loteState(t, e, base)
	if !own.Batch || own.Pending != 1 || len(own.Threads) != 1 || !own.Threads[0].Pending || !own.Threads[0].Comments[0].Pending || !own.Threads[0].Comments[0].CanEdit {
		t.Fatalf("lo que ve su autor: %+v", own)
	}
	if bj := loteState(t, &b, base); bj.Pending != 0 || len(bj.Threads) != 0 {
		t.Fatalf("beto no debe ver el pendiente: %+v", bj)
	}
	// La página: su autor ve el aviso; nadie más ve el texto ni el aviso; sobrevive a recargar (está en la base).
	if pg := body(e.get(t, base)); !strings.Contains(pg, "1 comentario pendiente") || strings.Contains(pg, "secreto pendiente") {
		t.Fatalf("página de ana: aviso sí, texto en la conversación no: %.300s", pg)
	}
	if pg := body(b.get(t, base)); strings.Contains(pg, "comentario pendiente") || strings.Contains(pg, "secreto") {
		t.Fatal("la página de beto no debe mencionar el pendiente")
	}
	// Beto no puede tocarlo aunque sea dueño: editar y borrar fallan, el historial no existe.
	for _, act := range []string{"editar", "borrar"} {
		if w := b.post(t, "/equipo/jig/comentarios/"+th.ID+"/"+act, nil, map[string]string{"json": `{"body":"mío"}`}); w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("beto %s: %d %s", act, w.Code, body(w))
		}
	}
	if w := b.get(t, "/equipo/jig/comentarios/"+th.ID+"/historial"); w.Code != http.StatusNotFound {
		t.Fatalf("historial de un pendiente ajeno: %d", w.Code)
	}
	// Ana lo edita antes de enviar.
	if w := e.post(t, "/equipo/jig/comentarios/"+th.ID+"/editar", nil, map[string]string{"json": `{"body":"secreto corregido @beto"}`}); w.Code != http.StatusOK || !strings.Contains(body(w), "secreto corregido") {
		t.Fatalf("editar pendiente: %d %s", w.Code, body(w))
	}

	// Un reparo sin resumen se rechaza y no publica nada.
	if w := e.post(t, base+"/revision/lote/enviar", nil, map[string]string{"json": `{"state":"concern","body":""}`}); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("reparo sin texto: %d %s", w.Code, body(w))
	}
	if w := e.post(t, base+"/revision/lote/enviar", nil, map[string]string{"json": `{"state":"raro"}`}); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("tipo raro: %d", w.Code)
	}
	if loteState(t, &b, base).Pending != 0 || len(loteState(t, &b, base).Threads) != 0 {
		t.Fatal("nada se publicó todavía")
	}
	// Sin sesión no se envía.
	if w := e.post(t, base+"/revision/lote/enviar", nil, map[string]string{"anon": "1", "json": `{"state":"comment"}`}); w.Code == http.StatusOK {
		t.Fatal("anónimo no envía")
	}

	// Envío con reparos.
	w = e.post(t, base+"/revision/lote/enviar", nil, map[string]string{"json": `{"state":"concern","body":"Falta cubrir el error"}`})
	if w.Code != http.StatusOK || !strings.Contains(body(w), `"sent":1`) {
		t.Fatalf("enviar: %d %s", w.Code, body(w))
	}
	if bj := loteState(t, &b, base); len(bj.Threads) != 1 || bj.Threads[0].Pending || !strings.Contains(bj.Threads[0].Comments[0].HTML, "secreto corregido") {
		t.Fatalf("beto ya lo ve: %+v", bj)
	}
	if own := loteState(t, e, base); own.Pending != 0 {
		t.Fatalf("ya no hay pendientes: %+v", own)
	}
	pg := body(b.get(t, base))
	if !strings.Contains(pg, "envió una revisión con 1 comentario") || !strings.Contains(pg, "dejó un reparo") {
		t.Fatalf("línea de tiempo: %.300s", pg)
	}
	// El aviso de la mención llegó al enviar, no antes.
	if n, _ := e.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &beto.ID, Limit: 10}); len(n) != 1 || n[0].Kind != "mention" {
		t.Fatalf("avisos de beto: %+v", n)
	}
	// Enviar otra vez «comentar» sin pendientes no hace nada.
	if w := e.post(t, base+"/revision/lote/enviar", nil, map[string]string{"json": `{"state":"comment"}`}); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("sin pendientes: %d", w.Code)
	}

	// Descartar borra los pendientes y no deja rastro.
	for i := 0; i < 2; i++ {
		e.post(t, base+"/comentarios", nil, map[string]string{"json": `{"body":"borrador","path":"a.go","side":"new","line":1,"pending":true}`})
	}
	if loteState(t, e, base).Pending != 2 {
		t.Fatal("dos pendientes")
	}
	if w := e.post(t, base+"/revision/lote/descartar", nil, map[string]string{"json": `{}`}); w.Code != http.StatusOK || !strings.Contains(body(w), `"discarded":2`) {
		t.Fatalf("descartar: %d %s", w.Code, body(w))
	}
	if loteState(t, e, base).Pending != 0 {
		t.Fatal("quedaron pendientes")
	}

	// Sin JS: un formulario con «estado=comment» y pendientes vuelve con un aviso.
	e.post(t, base+"/comentarios", url.Values{"body": {"otro"}, "path": {"a.go"}, "side": {"new"}, "line": {"1"}, "pendiente": {"1"}}, nil)
	if loteState(t, e, base).Pending != 1 {
		t.Fatal("el formulario clásico también admite pendiente=1")
	}
	if w := e.post(t, base+"/revision/lote/enviar", url.Values{"estado": {"comment"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("formulario: %d", w.Code)
	}
	if loteState(t, e, base).Pending != 0 || len(loteState(t, &b, base).Threads) != 2 {
		t.Fatal("el formulario clásico envía")
	}
}
