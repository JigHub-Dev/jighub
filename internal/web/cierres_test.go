package web_test

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"jighub/internal/store"
)

// El `fixes #N` del título de una propuesta no manda: quien une ve la lista y jighub apunta solo lo que deja marcado.
func TestMergeListsFixes(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.get(t, "/equipo/jig/tronco")
	if w := e.post(t, "/equipo/jig/issues", url.Values{"titulo": {"Uno"}, "plantilla": {"-"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("crear issue: %d", w.Code)
	}
	merge := func(n int, marked ...string) (closes string) {
		t.Helper()
		w := e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"errata, fixes #1"}, "modo": {"archivo"}, "ruta": {fmt.Sprintf("docs/c%d.md", n), "", ""}, "contenido": {"c\n", "", ""}})
		if w.Code != http.StatusSeeOther {
			t.Fatalf("proponer: %d", w.Code)
		}
		base := w.Header().Get("Location") // comparten numeración con los issues
		page := e.get(t, base).Body.String()
		if !strings.Contains(page, "Al unir se cerrarán") || !strings.Contains(page, `name="cierra" value="#1"`) {
			t.Fatal("quien une no ve lo que se cerrará")
		}
		before := len(lastJigd.lands)
		if w := e.postSeen(t, base+"/unir", url.Values{"version": {"1"}, "cierra": marked}); w.Code != http.StatusSeeOther {
			t.Fatalf("unir: %d", w.Code)
		}
		if len(lastJigd.lands) != before+1 {
			t.Fatalf("no entró nada: %v", lastJigd.lands)
		}
		motive := fmt.Sprint(lastJigd.lands[before]["motive"])
		_, token, _ := strings.Cut(motive, "[jh-")
		token, _, _ = strings.Cut(token, "]")
		if err := e.pool(t).QueryRow(context.Background(), "SELECT jsonb_array_length(closes)::text FROM change_marks WHERE token = $1", token).Scan(&closes); err != nil {
			t.Fatalf("sin marca apuntada: %v %s", err, motive)
		}
		return closes
	}
	if got := merge(1); got != "0" {
		t.Fatalf("sin marcar no cierra nada: %s", got)
	}
	if got := merge(2, "#1"); got != "1" {
		t.Fatalf("marcado, cierra: %s", got)
	}
}

// En una discusión, como en un issue: quien la abrió no reabre ni reescribe la que cerró otra persona, y bloqueada no edita sus
// comentarios (borrarlos sí).
func TestDiscussionAuthorLimits(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	e.get(t, "/equipo/jig/tronco")
	if _, err := e.pool(t).Exec(ctx, "UPDATE projects SET visibility = 'internal', discussions_on = true WHERE jigd_project = 'jig'"); err != nil {
		t.Fatal(err)
	}
	u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	beto := *e
	beto.sessionFor(t, u.ID)
	e.get(t, "/equipo/jig/discusiones")
	openDisc(t, &beto, "ideas", "Una idea", "Texto de la idea.", nil)
	base := "/equipo/jig/discusiones/1"
	state := func() string {
		var v string
		if err := e.pool(t).QueryRow(ctx, "SELECT state FROM discussions WHERE number = 1").Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	send := func(who *env, path string, form url.Values) string {
		t.Helper()
		w := who.post(t, path, form, nil)
		if w.Code != http.StatusSeeOther {
			t.Fatalf("%s %v: %d", path, form, w.Code)
		}
		return strings.Join(w.Header().Values("Set-Cookie"), ";")
	}
	cerrar, reabrir := url.Values{"accion": {"cerrar"}}, url.Values{"accion": {"reabrir"}}
	send(&beto, base+"/estado", cerrar)
	send(&beto, base+"/estado", reabrir)
	if state() != "abierta" {
		t.Fatal("reabre lo que cerró")
	}
	send(e, base+"/estado", cerrar)
	send(&beto, base+"/estado", cerrar) // cerrar otra vez no la hace suya
	if c := send(&beto, base+"/estado", reabrir); state() != "cerrada" || !strings.Contains(c, "discusion-cerrada") {
		t.Fatalf("la cerró otra persona: %s %s", state(), c)
	}
	var desc string
	if err := e.pool(t).QueryRow(ctx, "SELECT id::text FROM conv_comments WHERE role = 'description' AND subject_kind = 'discussion'").Scan(&desc); err != nil {
		t.Fatal(err)
	}
	com := "/equipo/jig/comentarios/" + desc + "/editar"
	if c := send(&beto, com, url.Values{"body": {"reescrita"}}); !strings.Contains(c, "discusion-cerrada") {
		t.Fatalf("ni la reescribe: %s", c)
	}
	send(e, base+"/estado", url.Values{"accion": {"bloquear"}})
	if c := send(&beto, com, url.Values{"body": {"reescrita"}}); !strings.Contains(c, "discusion-bloqueada") {
		t.Fatalf("bloqueada no se edita: %s", c)
	}
	if b := body(beto.get(t, base)); strings.Contains(b, com) || !strings.Contains(b, "solo quien modera puede reabrirla") {
		t.Fatal("la ficha no ofrece lo que no puede, y lo explica")
	}
}

// La ficha dice por qué un `fixes` no cerró el issue y deja cerrarlo por ese cambio a quien puede, sin JavaScript. Bloqueado, solo
// a triaje; el enlace a vincular nombres, solo a quien administra la organización.
func TestIssueFixNotClosed(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	e.get(t, "/equipo/jig/tronco")
	if _, err := e.pool(t).Exec(ctx, "UPDATE projects SET visibility = 'internal' WHERE jigd_project = 'jig'"); err != nil {
		t.Fatal(err)
	}
	u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	beto := *e
	beto.sessionFor(t, u.ID)
	if w := beto.post(t, "/equipo/jig/issues", url.Values{"titulo": {"Uno"}, "plantilla": {"-"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("crear issue: %d", w.Code)
	}
	link := func(tx int, why string) {
		t.Helper()
		if _, err := e.pool(t).Exec(ctx, `INSERT INTO issue_land_links (project_id, issue_project_id, issue_number, tx, rel, close_when, not_closed)
			SELECT id, id, 1, $1, 'refs', 'entrar', $2 FROM projects WHERE jigd_project = 'jig'`, tx, why); err != nil {
			t.Fatal(err)
		}
	}
	link(901, "sin_permiso") // cambios que no están en el tronco de la prueba: de nadie
	const base = "/equipo/jig/issues/1"
	page := func(who *env) string { return body(who.get(t, base)) }
	if b := page(e); !strings.Contains(b, "quien lo entró no puede cerrar este issue") || strings.Contains(b, "vinculado a una cuenta") ||
		!strings.Contains(b, `name="por_cambio" value="901"`) {
		t.Fatal("sin permiso: lo dice sin hablar de vincular y ofrece cerrar")
	}
	link(902, "sin_cuenta")
	if b := page(e); !strings.Contains(b, "su autor no está vinculado a una cuenta") || !strings.Contains(b, `href="/ajustes/autoria">Vincular su nombre`) {
		t.Fatal("sin cuenta: lo dice y enlaza a vincular")
	}
	if b := page(&beto); strings.Contains(b, "Vincular su nombre") || !strings.Contains(b, `name="por_cambio" value="902"`) {
		t.Fatal("quien lo abrió puede cerrarlo, pero no vincular nombres")
	}
	if _, err := e.pool(t).Exec(ctx, "UPDATE issues SET locked = true WHERE number = 1"); err != nil {
		t.Fatal(err)
	}
	form := url.Values{"accion": {"cerrar"}, "por_cambio": {"902"}, "de": {""}}
	if b := page(&beto); strings.Contains(b, `name="por_cambio"`) {
		t.Fatal("bloqueado: no se ofrece a quien no tiene triaje")
	}
	refused := beto.post(t, base+"/estado", form, nil) // lo que valga lo dice el estado, justo debajo
	state := func() string {
		var v string
		if err := e.pool(t).QueryRow(ctx, "SELECT i.state || ' ' || l.rel || ' ' || l.state FROM issues i JOIN issue_land_links l ON l.issue_project_id = i.project_id AND l.issue_number = i.number WHERE i.number = 1 AND l.tx = 902").Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if state() != "open refs pending" {
		t.Fatalf("bloqueado: tampoco vale el formulario: %d %s", refused.Code, state())
	}
	if w := e.post(t, base+"/estado", form, nil); w.Code != http.StatusSeeOther || state() != "closed fixes closed" {
		t.Fatalf("triaje cierra por el cambio: %d %s", w.Code, state())
	}
}

// La regla de la discusión se mira con la fila bloqueada, en la transacción que escribe: si la cierran mientras se guarda, no entra.
func TestDiscussionRuleInsideTheWrite(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	e.get(t, "/equipo/jig/tronco")
	if _, err := e.pool(t).Exec(ctx, "UPDATE projects SET visibility = 'internal', discussions_on = true WHERE jigd_project = 'jig'"); err != nil {
		t.Fatal(err)
	}
	u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	beto := *e
	beto.sessionFor(t, u.ID)
	e.get(t, "/equipo/jig/discusiones")
	openDisc(t, &beto, "ideas", "Una idea", "Texto de la idea.", nil)
	var desc string
	if err := e.pool(t).QueryRow(ctx, "SELECT id::text FROM conv_comments WHERE role = 'description' AND subject_kind = 'discussion'").Scan(&desc); err != nil {
		t.Fatal(err)
	}
	other, err := e.pool(t).Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Rollback(ctx) }()
	if _, err := other.Exec(ctx, "UPDATE discussions SET state = 'cerrada', closed_by = NULL WHERE number = 1"); err != nil {
		t.Fatal(err)
	}
	done := make(chan string)
	go func() {
		w := beto.post(t, "/equipo/jig/comentarios/"+desc+"/editar", url.Values{"body": {"reescrita"}}, nil)
		done <- strings.Join(w.Header().Values("Set-Cookie"), ";")
	}()
	time.Sleep(500 * time.Millisecond) // lo que tarda en llegar a la fila bloqueada
	if err := other.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	cookie := <-done
	var body string
	if err := e.pool(t).QueryRow(ctx, "SELECT body FROM conv_comments WHERE id = $1", desc).Scan(&body); err != nil {
		t.Fatal(err)
	}
	if body != "Texto de la idea." || !strings.Contains(cookie, "discusion-cerrada") {
		t.Fatalf("la escritura debía rechazarse: %q %s", body, cookie)
	}
}
