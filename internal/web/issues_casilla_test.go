package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Convertir una casilla en sub-issue: se abre colgado del padre, la casilla queda enlazada y se ve marcada al cerrarlo sin que
// cambie el texto. Con una revisión vieja o sin permiso no se abre nada.
func TestIssueTaskToSubIssueWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	base := "/equipo/jig/issues"
	if w := e.post(t, base, url.Values{"titulo": {"Plan"}, "plantilla": {"-"}, "body": {"- [ ] primera pieza\n- [ ] segunda"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	description := func() (text string, rev int) {
		if err := e.pool(t).QueryRow(ctx, "SELECT body, rev FROM conv_comments WHERE role = 'description' AND subject_kind = 'issue' AND subject_key = '1'").Scan(&text, &rev); err != nil {
			t.Fatal(err)
		}
		return text, rev
	}
	issues := func() (n int) {
		if err := e.pool(t).QueryRow(ctx, "SELECT count(*) FROM issues").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	convert := func(who *env, task, rev int, flash string) {
		t.Helper()
		w := who.post(t, base+"/1/casilla", url.Values{"n": {strconv.Itoa(task)}, "rev": {strconv.Itoa(rev)}}, nil)
		if c := strings.Join(w.Header().Values("Set-Cookie"), ";"); w.Code != http.StatusSeeOther || !strings.Contains(c, "jighub_flash="+flash) {
			t.Fatalf("casilla %d rev %d: %d %s", task, rev, w.Code, c)
		}
	}
	if b := body(e.get(t, base+"/1")); !strings.Contains(b, "Convertir en sub-issue: primera pieza") {
		t.Fatal("la ficha ofrece convertir")
	}
	_, rev := description()
	convert(e, 1, rev, "casilla-sub")
	text, next := description()
	if text != "- [ ] #2 primera pieza\n- [ ] segunda" || issues() != 2 {
		t.Fatalf("texto %q, %d issues", text, issues())
	}
	convert(e, 2, rev, "tarea-vieja")
	convert(e, 1, next, "casilla-no")
	if issues() != 2 {
		t.Fatal("un rechazo no abre nada")
	}
	if b := body(e.get(t, base+"/2")); !strings.Contains(b, "sub-issue de") || !strings.Contains(b, "primera pieza") {
		t.Fatal("el nuevo cuelga del padre con el texto de la casilla")
	}
	if b := body(e.get(t, base+"/1")); !strings.Contains(b, "Sub-issue #2 abierto") || !strings.Contains(b, "0 de 2") {
		t.Fatal("la casilla queda enlazada")
	}
	e.post(t, base+"/2/estado", url.Values{"accion": {"cerrar"}}, nil)
	if b := body(e.get(t, base+"/1")); !strings.Contains(b, "Sub-issue #2 cerrado") || !strings.Contains(b, "1 de 2") {
		t.Fatal("al cerrar el sub-issue la casilla se ve marcada")
	}
	if after, r := description(); after != text || r != next {
		t.Fatal("marcarla no reescribe la descripción")
	}

	// Quien no abrió el issue y no tiene triaje no convierte.
	u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	if _, err := e.pool(t).Exec(ctx, "UPDATE projects SET visibility = 'internal' WHERE jigd_project = 'jig'"); err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	beto := *e
	beto.sessionFor(t, u.ID)
	if b := body(beto.get(t, base+"/1")); strings.Contains(b, "Convertir en sub-issue") {
		t.Fatal("sin poder editar la descripción no se ofrece")
	}
	w := beto.post(t, base+"/1/casilla", url.Values{"n": {"2"}, "rev": {strconv.Itoa(next)}}, nil)
	if issues() != 2 {
		t.Fatalf("un lector no convierte lo ajeno: %d", w.Code)
	}
}
