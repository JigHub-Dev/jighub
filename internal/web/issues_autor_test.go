package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// D36 por la web: quien abrió un issue sin triaje no reabre lo que cerró otra persona, ni reabre o reescribe uno bloqueado, y la
// ficha no le ofrece botones que luego fallan.
func TestIssueAuthorLimitsWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	e.get(t, "/equipo/jig/tronco") // registra el proyecto, que nace privado: se abre a la organización para que Beto lo vea
	if _, err := e.pool(t).Exec(ctx, "UPDATE projects SET visibility = 'internal' WHERE jigd_project = 'jig'"); err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	beto := *e
	beto.sessionFor(t, u.ID)

	base := "/equipo/jig/issues"
	if w := beto.post(t, base, url.Values{"titulo": {"Original"}, "plantilla": {"-"}, "body": {"- [ ] paso"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	page := func() string { return body(beto.get(t, base+"/1")) }
	send := func(who *env, path string, form url.Values, flash string) {
		t.Helper()
		w := who.post(t, path, form, nil)
		if c := strings.Join(w.Header().Values("Set-Cookie"), ";"); w.Code != http.StatusSeeOther || flash != "" && !strings.Contains(c, "jighub_flash="+flash) {
			t.Fatalf("%s %v: %d %s", path, form, w.Code, c)
		}
	}
	state := func() string {
		var v string
		if err := e.pool(t).QueryRow(ctx, "SELECT state || ' ' || title FROM issues WHERE number = 1").Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	reopen := url.Values{"accion": {"reabrir"}}
	send(&beto, base+"/1/comentarios", url.Values{"body": {"- [ ] mio"}}, "")
	var own string
	if err := e.pool(t).QueryRow(ctx, "SELECT id::text FROM conv_comments WHERE role = 'comment' AND subject_kind = 'issue' AND subject_key = '1'").Scan(&own); err != nil {
		t.Fatal(err)
	}
	mine := "/equipo/jig/comentarios/" + own
	if b := page(); !strings.Contains(b, mine+"/editar") || !strings.Contains(b, mine+"/borrar") || strings.Contains(b, "no podrás reabrirlo") {
		t.Fatal("sin bloqueo edita y borra lo suyo, y cerrar no avisa de nada")
	}

	// Bloqueado y abierto: puede cerrar, con el aviso delante; de su comentario solo queda borrar.
	send(e, base+"/1/bloqueo", url.Values{"accion": {"bloquear"}, "motivo": {"ruido"}}, "")
	if b := page(); !strings.Contains(b, "Si lo cierras no podrás reabrirlo") || !strings.Contains(b, "Cerrar el issue") || strings.Contains(b, mine+"/editar") || strings.Contains(b, mine+"/tarea") || !strings.Contains(b, mine+"/borrar") {
		t.Fatal("bloqueado: avisa antes de cerrar y del comentario propio solo ofrece borrar")
	}
	send(&beto, mine+"/editar", url.Values{"body": {"cambiado"}}, "issue-autor-comentario")
	send(&beto, mine+"/tarea", url.Values{"n": {"1"}, "rev": {"0"}}, "issue-autor-comentario")
	send(e, base+"/1/bloqueo", url.Values{"accion": {"desbloquear"}}, "")

	// Lo que cerró quien lo abrió, lo reabre.
	send(&beto, base+"/1/estado", url.Values{"accion": {"cerrar"}}, "issue-cerrado")
	if !strings.Contains(page(), "Reabrir el issue") {
		t.Fatal("reabre lo que cerró")
	}
	send(&beto, base+"/1/estado", reopen, "issue-reabierto")

	// Lo que cerró otra persona, no: ni por el botón ni junto a un comentario (que sí queda).
	send(e, base+"/1/estado", url.Values{"accion": {"cerrar"}}, "issue-cerrado")
	if b := page(); strings.Contains(b, "Reabrir el issue") || !strings.Contains(b, "Este issue lo cerró otra persona") {
		t.Fatal("la ficha explica por qué no reabre y no ofrece el botón")
	}
	send(&beto, base+"/1/estado", reopen, "issue-autor-cerrado")
	send(&beto, base+"/1/titulo", url.Values{"titulo": {"Reescrito"}}, "issue-autor-cerrado")
	send(&beto, base+"/1/descripcion", url.Values{"body": {"nada"}}, "issue-autor-cerrado")
	send(&beto, base+"/1/comentarios", url.Values{"accion": {"reabrir"}, "body": {"sigue pasando"}}, "issue-autor-cerrado")
	if state() != "closed Original" || !strings.Contains(page(), "sigue pasando") {
		t.Fatal("sigue cerrado y el comentario queda: " + state())
	}

	// Lo que cerró un cambio lo reabre diciendo qué sigue fallando; sin comentario, no. Todo con formularios, sin JavaScript.
	if _, err := e.pool(t).Exec(ctx, "UPDATE issues SET closed_by_tx = 5 WHERE number = 1"); err != nil {
		t.Fatal(err)
	}
	if b := page(); !strings.Contains(b, "Reabrir el issue") || !strings.Contains(b, "para reabrirlo el comentario es obligatorio") {
		t.Fatal("la ficha ofrece reabrir y pide el comentario")
	}
	send(&beto, base+"/1/estado", reopen, "issue-autor-motivo")
	send(&beto, base+"/1/comentarios", url.Values{"accion": {"reabrir"}, "body": {"  "}}, "issue-autor-motivo")
	if state() != "closed Original" {
		t.Fatal("sin decir qué falla sigue cerrado: " + state())
	}
	send(&beto, base+"/1/comentarios", url.Values{"accion": {"reabrir"}, "body": {"aún falla al guardar"}}, "")
	if state() != "open Original" || !strings.Contains(page(), "aún falla al guardar") {
		t.Fatal("reabre con su comentario: " + state())
	}
	send(e, base+"/1/estado", url.Values{"accion": {"cerrar"}}, "issue-cerrado")

	// Bloqueado: ni reabrir ni reescribir, tampoco por las rutas de comentarios.
	var desc string
	if err := e.pool(t).QueryRow(ctx, "SELECT id::text FROM conv_comments WHERE role = 'description' AND subject_kind = 'issue' AND subject_key = '1'").Scan(&desc); err != nil {
		t.Fatal(err)
	}
	com := "/equipo/jig/comentarios/" + desc
	send(e, base+"/1/bloqueo", url.Values{"accion": {"bloquear"}, "motivo": {"ruido"}}, "")
	if b := page(); strings.Contains(b, "Cambiar el título") || strings.Contains(b, "Editar la descripción") || strings.Contains(b, com+"/tarea") || !strings.Contains(b, "El issue está bloqueado") {
		t.Fatal("bloqueado: sin editores ni casillas, y con el motivo")
	}
	send(&beto, base+"/1/titulo", url.Values{"titulo": {"Otro"}}, "issue-autor-bloqueado")
	send(&beto, base+"/1/descripcion", url.Values{"body": {"nada"}}, "issue-autor-bloqueado")
	send(&beto, com+"/editar", url.Values{"body": {"nada"}}, "issue-autor-bloqueado")
	send(&beto, com+"/tarea", url.Values{"n": {"1"}, "rev": {"0"}}, "issue-autor-bloqueado")
	send(&beto, base+"/1/estado", reopen, "issue-autor-bloqueado")
	send(&beto, mine+"/borrar", nil, "")
	var gone bool
	if err := e.pool(t).QueryRow(ctx, "SELECT deleted_at IS NOT NULL FROM conv_comments WHERE id::text = $1", own).Scan(&gone); err != nil || !gone {
		t.Fatal("bloqueado, borra lo suyo: ", err)
	}
	var text string
	if err := e.pool(t).QueryRow(ctx, "SELECT body FROM conv_comments WHERE id::text = $1", desc).Scan(&text); err != nil || text != "- [ ] paso" || state() != "closed Original" {
		t.Fatal("no cambió nada: ", text, state(), err)
	}

	// Quien mantiene el proyecto, igual que antes.
	send(e, base+"/1/titulo", url.Values{"titulo": {"Corregido"}}, "")
	send(e, base+"/1/estado", reopen, "issue-reabierto")
	if state() != "open Corregido" {
		t.Fatal(state())
	}
}
