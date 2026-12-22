package web_test

import (
	"bufio"
	"context"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

func TestAuditoriaFiltrosYPaginacionEnLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org := mustOrg(t, e)
	if _, err := e.pl.Exec(ctx, `INSERT INTO audit_events (org_id, action, resource_kind, resource_id, result) SELECT $1, 'project.updated', 'project', 'proyecto-' || g, CASE WHEN g % 2 = 0 THEN 'denied' ELSE 'ok' END FROM generate_series(1, 120) g`, org.ID); err != nil {
		t.Fatal(err)
	}
	b := expect(t, e.get(t, "/orgs/equipo/auditoria"), 200, "Buscar", "Descargar CSV", "Descargar JSON Lines", "Más antiguos", "Cambió el proyecto")
	if strings.Contains(b, "Quitar filtros") {
		t.Error("sin filtros no se ofrece quitarlos")
	}
	// Con filtros, el enlace a la página siguiente los conserva.
	b = expect(t, e.get(t, "/orgs/equipo/auditoria?accion=project.updated&resultado=denegado&q=proyecto"), 200, "Quitar filtros", "denegado", "Más antiguos")
	for _, want := range []string{"accion=project.updated", "resultado=denegado", "q=proyecto", "antes="} {
		if !strings.Contains(b, want) {
			t.Errorf("el enlace «Más antiguos» pierde %q", want)
		}
	}
	if strings.Contains(b, "proyecto-1<") || strings.Count(b, `class="fila"`) != 50 {
		t.Errorf("filas de la página: %d", strings.Count(b, `class="fila"`))
	}
	// Las descargas heredan los filtros.
	if !strings.Contains(b, "/orgs/equipo/auditoria.csv?") || !strings.Contains(b, "resultado=denegado") {
		t.Error("los enlaces de descarga llevan los filtros")
	}
	expect(t, e.get(t, "/orgs/equipo/auditoria?q=no-existe-nada"), 200, "Ningún evento cumple esos filtros")
	expect(t, e.get(t, "/orgs/equipo/auditoria?desde=ayer"), 200, "La fecha inicial no es válida")
}

func TestAuditoriaDescargas(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org := mustOrg(t, e)
	tok := "jh_pat_" + strings.Repeat("Zy9xW8vU", 6)
	if _, err := e.pl.Exec(ctx, `INSERT INTO audit_events (org_id, action, resource_kind, resource_id, detail) VALUES ($1, 'token.created', 'token', 'x', $2::jsonb), ($1, 'org.created', 'org', '=HYPERLINK("http://x")', '{}')`,
		org.ID, `{"nombre":"ci","token":"`+tok+`","nota":"con `+tok+`"}`); err != nil {
		t.Fatal(err)
	}
	w := e.get(t, "/orgs/equipo/auditoria.csv?accion=token.created")
	b := expect(t, w, 200)
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/csv") {
		t.Errorf("Content-Type %q", ct)
	}
	if cd := w.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, `attachment; filename="auditoria-equipo-`) || !strings.HasSuffix(cd, `.csv"`) {
		t.Errorf("Content-Disposition %q", cd)
	}
	if w.Header().Get("X-Jighub-Filas") != "1" || w.Header().Get("X-Jighub-Truncado") != "false" || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("cabeceras de la descarga: %v", w.Header())
	}
	recs, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(b, "\xEF\xBB\xBF"))).ReadAll()
	if err != nil || len(recs) != 2 || recs[0][0] != "id" || recs[1][5] != "token.created" || recs[1][2] != "equipo" {
		t.Fatalf("CSV: %v %v", err, recs)
	}
	if strings.Contains(b, tok) {
		t.Fatal("el CSV deja salir un secreto")
	}
	// Una celda que parece fórmula se neutraliza.
	b = expect(t, e.get(t, "/orgs/equipo/auditoria.csv?accion=org.created&q=hyperlink"), 200)
	if !strings.Contains(b, `'=HYPERLINK`) {
		t.Errorf("fórmula sin neutralizar: %s", b)
	}

	w = e.get(t, "/orgs/equipo/auditoria.jsonl")
	b = expect(t, w, 200)
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/x-ndjson") || !strings.HasSuffix(w.Header().Get("Content-Disposition"), `.jsonl"`) {
		t.Errorf("tipo %q, disposición %q", ct, w.Header().Get("Content-Disposition"))
	}
	n := 0
	sc := bufio.NewScanner(strings.NewReader(b))
	for sc.Scan() {
		var o map[string]any
		if err := json.Unmarshal(sc.Bytes(), &o); err != nil {
			t.Fatalf("línea JSON inválida %q: %v", sc.Text(), err)
		}
		n++
	}
	if n < 3 || strings.Contains(b, tok) {
		t.Fatalf("JSONL: %d líneas, secreto %v", n, strings.Contains(b, tok))
	}
	// Las descargas quedan en la auditoría.
	expect(t, e.get(t, "/orgs/equipo/auditoria?accion=audit.exported"), 200, "Exportó la auditoría", "formato: csv")

	// Quien no es dueño no descarga. Sin sesión: la organización pública (la de esta instalación de prueba) manda a entrar y no
	// entrega nada; la privada, que no se ve desde fuera, no existe.
	beto, _ := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if _, err := e.pl.Exec(ctx, `INSERT INTO org_members (org_id, user_id, role) VALUES ($1, $2, 'maintainer')`, org.ID, beto.ID); err != nil {
		t.Fatal(err)
	}
	e2 := *e
	e2.cookie = e.loginAs(t, "beto")
	for _, p := range []string{"/orgs/equipo/auditoria.csv", "/orgs/equipo/auditoria.jsonl", "/orgs/equipo/auditoria"} {
		if w := e2.get(t, p); w.Code != http.StatusForbidden {
			t.Errorf("%s para un mantenedor: %d", p, w.Code)
		}
	}
	if w := e.anon(t, "/orgs/equipo/auditoria.csv"); w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/entrar") || strings.Contains(w.Body.String(), "token.created") {
		t.Errorf("sin sesión, una organización pública manda a entrar: %d %s", w.Code, w.Header().Get("Location"))
	}
	if _, err := e.pl.Exec(ctx, `UPDATE organizations SET private = true WHERE id = $1`, org.ID); err != nil {
		t.Fatal(err)
	}
	if w := e.anon(t, "/orgs/equipo/auditoria.csv"); w.Code != http.StatusNotFound {
		t.Errorf("sin sesión, una organización que no se ve no existe: %d", w.Code)
	}
	// Las rutas solo son de lectura: un POST sin origen no entra.
	r := httptest.NewRequest(http.MethodPost, origin+"/orgs/equipo/auditoria.csv", strings.NewReader(url.Values{}.Encode()))
	r.AddCookie(e.cookie)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	if rec.Code != http.StatusForbidden {
		t.Errorf("POST sin origen: %d", rec.Code)
	}
}

func TestAuditoriaDeLaInstalacion(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	if _, err := e.pl.Exec(ctx, `INSERT INTO audit_events (action, resource_kind, resource_id, result, ip) VALUES ('auth.login.failed', 'user', 'desconocido', 'denied', '198.51.100.9')`); err != nil {
		t.Fatal(err)
	}
	// Ana es dueña de la organización pero no administra la instalación: la ruta no existe para ella.
	for _, p := range []string{"/admin/auditoria", "/admin/auditoria.csv", "/admin/auditoria.jsonl"} {
		if w := e.get(t, p); w.Code != http.StatusNotFound {
			t.Errorf("%s sin ser administradora: %d", p, w.Code)
		}
	}
	if _, err := e.pl.Exec(ctx, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/admin/auditoria"), 200, "Auditoría de la instalación", "Entrada fallida", "sin organización")
	w := e.get(t, "/admin/auditoria.csv?accion=auth.login.failed")
	expect(t, w, 200, "auth.login.failed", "198.51.100.9")
	if !strings.Contains(w.Header().Get("Content-Disposition"), "auditoria-instalacion-") {
		t.Errorf("nombre del archivo: %q", w.Header().Get("Content-Disposition"))
	}
	expect(t, e.get(t, "/admin/auditoria?accion=audit.exported"), 200, "Exportó la auditoría")
}
