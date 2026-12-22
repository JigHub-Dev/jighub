package web_test

import (
	"context"
	"net/http"
	"net/url"
	"path"
	"strings"
	"testing"
	"time"

	"jighub/internal/issueimport"
	"jighub/internal/store"
)

const csvDeJira = "\ufeffIssue key,Summary,Description,Status,Labels,Labels,Reporter,Created\n" +
	"ABC-1,Falla al entrar,\"Mira @ana y #1\",Done,bug,ui,Pepe,2024-03-05\n" +
	"ABC-2,,sin título,Open,,,,\n" +
	"ABC-3,Otra,texto,To Do,,,,\n"

func csvColumnas() url.Values {
	return url.Values{"t": {"1"}, "b": {"2"}, "s": {"3"}, "l": {"4", "5"}, "h": {"-1"}, "f": {"7"}, "a": {"6"}, "i": {"0"}}
}

// De subir el archivo a leer lo que llegó, y repetir sin duplicar.
func TestImportarCSVPorLaWeb(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.login(t)
	const form = "/equipo/jig/issues/importar/csv"
	expect(t, e.get(t, form), 200, `name="archivo"`)
	run := func() issueimport.Run {
		t.Helper()
		w := e.upload(t, form, []byte(csvDeJira))
		at := w.Header().Get("Location")
		if w.Code != http.StatusSeeOther || !strings.HasPrefix(at, form+"/") {
			t.Fatalf("subir: %d %q", w.Code, at)
		}
		expect(t, e.get(t, at), 200, "Vista previa", "Fila 3: no tiene título")
		w = e.cpost(t, at+"/importar", csvColumnas())
		to := w.Header().Get("Location")
		if w.Code != http.StatusSeeOther || !strings.Contains(to, "/issues/importar/run/") {
			t.Fatalf("importar: %d %q", w.Code, to)
		}
		id := path.Base(to)
		if !e.srv.ImportManager().Wait(id, 30*time.Second) {
			t.Fatal("no terminó")
		}
		r, _ := e.srv.ImportManager().Get(id)
		expect(t, e.get(t, to), 200, "Terminada", "Fila 3")
		return r
	}
	first := run()
	if first.Status != issueimport.Done || first.Created != 2 || first.Failed != 1 {
		t.Fatalf("%+v", first)
	}
	var text, author string
	if err := e.pl.QueryRow(ctx, `SELECT body, author_name FROM conv_comments WHERE role = 'description' AND body LIKE '%ABC-1%'`).Scan(&text, &author); err != nil {
		t.Fatal(err)
	}
	if author != "ana" || !strings.Contains(text, `\@ana`) || !strings.Contains(text, "`Pepe`") {
		t.Errorf("autor %q, texto %q", author, text)
	}
	again := run()
	if again.Created != 0 || again.Unchanged != 2 || again.Failed != 1 {
		t.Errorf("repetir: %+v", again)
	}
	var n int
	if err := e.pl.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action IN ('issues.import.start', 'issues.import.finish')`).Scan(&n); err != nil || n != 4 {
		t.Errorf("auditoría: %d %v", n, err)
	}
}

func TestImportarCSVPermisos(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.login(t)
	owner := e.cookie
	const form = "/equipo/jig/issues/importar/csv"
	at := e.upload(t, form, []byte(csvDeJira)).Header().Get("Location")
	if !strings.HasPrefix(at, form+"/") {
		t.Fatalf("subir: %q", at)
	}
	org := mustOrg(t, e)
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE projects SET visibility = 'public' WHERE id = $1`, p.ID)

	// Sin sesión.
	for _, to := range []string{form, at} {
		if w := e.anon(t, to); w.Code == http.StatusOK {
			t.Errorf("sin sesión se ve %s", to)
		}
	}
	// Quien no mantiene el proyecto no ve el formulario, no sube y no importa.
	if _, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "leo", DisplayName: "Leo"}); err != nil {
		t.Fatal(err)
	}
	e.cookie = e.loginAs(t, "leo")
	for _, to := range []string{form, at} {
		if w := e.get(t, to); w.Code != http.StatusSeeOther { // deny avisa y devuelve a otra página
			t.Errorf("%s sin permiso: %d", to, w.Code)
		}
	}
	if to := e.upload(t, form, []byte(csvDeJira)).Header().Get("Location"); strings.HasPrefix(to, form+"/") {
		t.Errorf("subió sin permiso: %s", to)
	}
	e.cpost(t, at+"/importar", csvColumnas())
	// Otra dueña no ve ni importa el archivo que subió ana.
	eva, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: eva.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	e.cookie = e.loginAs(t, "eva")
	if w := e.get(t, at); w.Code != http.StatusSeeOther || w.Header().Get("Location") != form {
		t.Errorf("archivo ajeno: %d", w.Code)
	}
	e.cpost(t, at+"/importar", csvColumnas())
	if _, ok := e.srv.ImportManager().Latest(p.ID); ok {
		t.Error("alguien sin derecho arrancó una importación")
	}
	e.cookie = owner

	// Con la sección apagada no hay ni formulario ni importación.
	e.exec(t, `UPDATE projects SET issues_off = true WHERE id = $1`, p.ID)
	expect(t, e.get(t, form), 404, "Esta sección está apagada")
	expect(t, e.upload(t, form, []byte(csvDeJira)), 404)
	expect(t, e.cpost(t, at+"/importar", csvColumnas()), 404)
	// Archivado: solo lectura.
	e.exec(t, `UPDATE projects SET issues_off = false, archived_at = now() WHERE id = $1`, p.ID)
	expect(t, e.upload(t, form, []byte(csvDeJira)), 403)
}

// Lo que se vuelve a mirar mientras la importación corre.
func TestImportacionSeVuelveAComprobar(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.login(t)
	e.get(t, "/equipo/jig/issues")
	org := mustOrg(t, e)
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	ana := mustUser(t, e, "ana")
	check := e.srv.ImportCheck(ana.ID, p.ID)
	if err := check(ctx); err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE projects SET issues_off = true WHERE id = $1`, p.ID)
	if check(ctx) == nil {
		t.Error("siguió con los issues apagados")
	}
	e.exec(t, `UPDATE projects SET issues_off = false WHERE id = $1`, p.ID)
	e.exec(t, `UPDATE users SET disabled_at = now() WHERE id = $1`, ana.ID)
	if check(ctx) == nil {
		t.Error("siguió con la cuenta deshabilitada")
	}
}
