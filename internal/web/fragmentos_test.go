package web_test

import (
	"context"
	"github.com/google/uuid"
	"jighub/internal/fragmentos"
	"jighub/internal/purgados"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

func TestFragmentos(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	anon := &env{h: e.h, q: e.q}
	beto, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	other := &env{h: e.h, q: e.q, srv: e.srv, service: e.service, pl: e.pl}
	other.sessionFor(t, beto.ID)

	expect(t, e.get(t, "/fragmentos/nuevo"), 200, "Nuevo fragmento", "Quién lo ve")
	w := e.cpost(t, "/fragmentos", url.Values{"descripcion": {"Informe"}, "visibilidad": {"secreto"}, "nombre": {"notas.md"}, "contenido": {"# Hola\r\nmundo"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d %.300s", w.Code, body(w))
	}
	href := w.Header().Get("Location")
	if !strings.HasPrefix(href, "/fragmentos/") || len(href) != len("/fragmentos/")+22 {
		t.Fatalf("dirección: %q", href)
	}

	// Un secreto se lee sin sesión con el enlace, sin indexarse, y no sale en el perfil.
	w = anon.get(t, href)
	expect(t, w, 200, "notas.md", "Informe", "Secreto con enlace")
	if !strings.Contains(w.Header().Get("X-Robots-Tag"), "noindex") {
		t.Error("un secreto lleva noindex")
	}
	expect(t, anon.get(t, "/u/ana/fragmentos"), 200, "No hay fragmentos públicos")
	raw := anon.get(t, href+"/crudo/@1/notas.md")
	if body(raw) != "# Hola\nmundo" || raw.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Errorf("crudo: %q %q", body(raw), raw.Header().Get("Content-Type"))
	}

	// Privado: nadie más, y responde como lo que no existe.
	edit := url.Values{"rev": {"1"}, "visibilidad": {"privado"}, "nombre": {"notas.md"}, "contenido": {"segunda"}}
	if w = e.cpost(t, href+"/editar", edit); w.Code != http.StatusSeeOther {
		t.Fatalf("editar: %d %.300s", w.Code, body(w))
	}
	for _, v := range []*env{anon, other} {
		if w = v.get(t, href); w.Code != http.StatusNotFound {
			t.Errorf("un privado no se ve: %d", w.Code)
		}
	}
	expect(t, e.get(t, href+"/comparar?de=1&a=2"), 200, "De la versión 1 a la 2", "segunda")
	if w = e.cpost(t, href+"/editar", edit); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("editar sobre una versión vieja no pisa: %d", w.Code)
	}

	// Público: en el perfil; otra persona comenta y lo copia, pero no lo cambia.
	edit.Set("rev", "2")
	edit.Set("visibilidad", "publico")
	if w = e.cpost(t, href+"/editar", edit); w.Code != http.StatusSeeOther {
		t.Fatalf("publicar: %d", w.Code)
	}
	expect(t, anon.get(t, "/u/ana/fragmentos"), 200, "notas.md")
	if w = other.cpost(t, href+"/editar", edit); w.Code != http.StatusForbidden {
		t.Errorf("beto no edita lo ajeno: %d", w.Code)
	}
	if w = other.cpost(t, href+"/comentarios", url.Values{"body": {"buen informe"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("comentar: %d", w.Code)
	}
	expect(t, e.get(t, href), 200, "buen informe")
	w = other.cpost(t, href+"/copiar", url.Values{})
	copyHref := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || copyHref == href {
		t.Fatalf("copiar: %d %q", w.Code, copyHref)
	}
	expect(t, other.get(t, copyHref), 200, "copia de un fragmento de ana", "ver el original")

	// Borrar elimina de verdad: historia y comentarios incluidos.
	if w = e.cpost(t, href+"/borrar", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("borrar: %d", w.Code)
	}
	if w = e.get(t, href); w.Code != http.StatusNotFound {
		t.Errorf("borrado: %d", w.Code)
	}
	var n int
	if err := e.pool(t).QueryRow(ctx, `SELECT count(*) FROM snippet_comments`).Scan(&n); err != nil || n != 0 {
		t.Errorf("quedan %d comentarios (%v)", n, err)
	}
	expect(t, other.get(t, copyHref), 200, "copia de un fragmento de ana")
}

func TestFragmentosReporteRetieneElBorrado(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	beto, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	other := &env{h: e.h, q: e.q, srv: e.srv, service: e.service, pl: e.pl}
	other.sessionFor(t, beto.ID)
	w := e.cpost(t, "/fragmentos", url.Values{"visibilidad": {"publico"}, "nombre": {"a.txt"}, "contenido": {"x"}})
	href := w.Header().Get("Location")
	if w = other.cpost(t, "/reportar", url.Values{"direccion": {href}, "motivo": {"spam"}}); w.Code >= 400 {
		t.Fatalf("reportar: %d %.300s", w.Code, body(w))
	}
	if w = e.cpost(t, href+"/borrar", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("borrar: %d", w.Code)
	}
	var deleted bool
	if err := e.pool(t).QueryRow(ctx, `SELECT deleted_at IS NOT NULL FROM snippets`).Scan(&deleted); err != nil || !deleted {
		t.Fatalf("con un reporte abierto se conserva, marcado: %v %v", deleted, err)
	}
	if w = other.get(t, href); w.Code != http.StatusNotFound {
		t.Errorf("y deja de verse: %d", w.Code)
	}
}

// Un reporte sin cuenta también se puede ocultar desde la cola.
func TestFragmentosReporteSinCuentaSeOculta(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	admin(t, e, "ana")
	beto, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	other := &env{h: e.h, q: e.q, srv: e.srv, service: e.service, pl: e.pl}
	other.sessionFor(t, beto.ID)
	anon := &env{h: e.h, q: e.q}
	w := other.cpost(t, "/fragmentos", url.Values{"visibilidad": {"publico"}, "nombre": {"a.txt"}, "contenido": {"spam"}})
	href := w.Header().Get("Location")
	if w = anon.cpost(t, "/reportar", url.Values{"direccion": {href}, "motivo": {"spam"}}); w.Code >= 400 {
		t.Fatalf("reportar: %d %.300s", w.Code, body(w))
	}
	var id, kind, stored string
	if err := e.pool(t).QueryRow(ctx, `SELECT id::text, target_kind, concat_ws(' ', target_id, target_label, target_href) FROM reports WHERE reporter_id IS NULL`).Scan(&id, &kind, &stored); err != nil || kind != "snippet" {
		t.Fatalf("tipo del reporte: %q %v", kind, err)
	}
	if strings.Contains(stored, strings.TrimPrefix(href, "/fragmentos/")) {
		t.Errorf("la denuncia guarda la dirección: %s", stored)
	}
	expect(t, e.get(t, "/moderacion"), 200, "Ocultar el contenido")
	if w = e.cpost(t, "/moderacion/"+id+"/resolver", url.Values{"resolucion": {"ocultado"}}); w.Code >= 400 {
		t.Fatalf("resolver: %d %.300s", w.Code, body(w))
	}
	if w = anon.get(t, href); w.Code != http.StatusNotFound {
		t.Errorf("oculto: %d", w.Code)
	}
}

// La lista de tipos de `reports` conserva los que había y admite los de fragmentos.
func TestFragmentosTiposDeDenuncia(t *testing.T) {
	e := newEnv(t)
	for _, kind := range []string{"user", "project", "discussion", "comment", "issue", "proposal", "org", "app", "attachment", "url", "snippet", "snippet-comment"} {
		if _, err := e.pool(t).Exec(context.Background(), `INSERT INTO reports (target_kind, target_id, target_label, target_href, reason, detail) VALUES ($1, $1, '', '', 'spam', '')`, kind); err != nil {
			t.Errorf("%s: %v", kind, err)
		}
	}
}

// Restaurar un respaldo no devuelve lo eliminado: la lista se aplica también a los fragmentos.
func TestFragmentosLoEliminadoNoVuelve(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	w := e.cpost(t, "/fragmentos", url.Values{"visibilidad": {"secreto"}, "nombre": {"a"}, "contenido": {"clave"}})
	key := strings.TrimPrefix(w.Header().Get("Location"), "/fragmentos/")
	href := "/fragmentos/" + key
	expect(t, e.cpost(t, href+"/editar", url.Values{"rev": {"1"}, "visibilidad": {"secreto"}, "nombre": {"a"}, "contenido": {"limpio"}}), 303)
	var id uuid.UUID
	if err := e.pool(t).QueryRow(ctx, `SELECT id FROM snippets WHERE key = $1`, key).Scan(&id); err != nil {
		t.Fatal(err)
	}
	// Como en un respaldo anterior: la versión 1 sigue, y la base no sabe que se eliminó.
	entry := purgados.NewSnippetVersion(id, 1)
	svc := fragmentos.New(e.pool(t))
	if err := svc.Reapply(ctx, entry); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, href+"/historia"), 200, "1 versión")
	if err := svc.Reapply(ctx, purgados.NewSnippetVersion(id, 2)); err != nil {
		t.Fatal(err)
	}
	if w := e.get(t, href); w.Code != http.StatusNotFound {
		t.Errorf("sin versiones no queda fragmento: %d", w.Code)
	}
}
