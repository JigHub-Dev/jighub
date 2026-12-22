package web_test

import (
	"context"
	"encoding/csv"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"jighub/internal/boards"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// filasCSV exige un CSV de descarga y devuelve sus líneas, con la cabecera primero.
func filasCSV(t *testing.T, w *httptest.ResponseRecorder) [][]string {
	t.Helper()
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/csv") {
		t.Fatalf("descarga: %d %s", w.Code, w.Header().Get("Content-Type"))
	}
	rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(w.Body.String(), "\ufeff"))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestCSVDeIssues(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/issues"
	e.get(t, "/equipo/jig/tronco")
	for _, title := range []string{"=HYPERLINK(1)", "Se cierra luego"} {
		if w := e.post(t, base, url.Values{"titulo": {title}, "body": {"x"}, "plantilla": {"-"}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("abrir %q: %d", title, w.Code)
		}
	}
	e.post(t, base+"/2/estado", url.Values{"motivo": {"no-se-hara"}}, nil)
	expect(t, e.get(t, base), 200, "Descargar CSV", base+"/csv?q=is%3Aopen")

	// Sin filtro, como la lista: solo los abiertos, y el título no se lee como fórmula.
	rows := filasCSV(t, e.get(t, base+"/csv"))
	title := slices.Index(rows[0], "titulo")
	if len(rows) != 2 || rows[1][title] != "'=HYPERLINK(1)" {
		t.Fatalf("abiertos: %q", rows)
	}
	if strings.Contains(strings.Join(rows[0], ","), "correo") {
		t.Fatal("no hay columnas de correo")
	}
	rows = filasCSV(t, e.get(t, base+"/csv?q=is%3Aclosed"))
	if len(rows) != 2 || rows[1][title] != "Se cierra luego" {
		t.Fatalf("cerrados: %q", rows)
	}

	// Pide sesión: sin ella no sale nada.
	cookie := e.cookie
	e.cookie = nil
	if w := e.get(t, base+"/csv"); w.Code == http.StatusOK || strings.Contains(w.Body.String(), "HYPERLINK") {
		t.Fatalf("sin sesión: %d", w.Code)
	}
	e.cookie = cookie

	// Freno de ritmo por persona (ya van dos descargas).
	var last *httptest.ResponseRecorder
	for range 9 {
		last = e.get(t, base+"/csv")
	}
	if last.Code != http.StatusTooManyRequests || last.Header().Get("Retry-After") == "" {
		t.Fatalf("la undécima: %d", last.Code)
	}
}

// El CSV de un tablero no lleva los ítems de proyectos que quien descarga no lee, ni dice cuántos son; sin sesión no hay.
func TestCSVDeTablero(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	q := store.New(e.pl)
	org, user := mustOrg(t, e), mustUser(t, e, "ana")
	c := conv.New(e.pl, q)
	lab := labels.New(q, c)
	iss := issues.New(e.pl, q, c, lab)
	svc := boards.New(e.pl, q, iss, lab)
	actor := conv.User(user.ID, user.Handle)
	b, err := svc.Create(ctx, org.ID, actor, boards.BoardInput{Title: "Plan", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range [][2]string{{"acuario", "public"}, {"secreto", "private"}} {
		row, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: p[0], Name: p[0], JigdProject: p[0], Visibility: p[1]})
		if err != nil {
			t.Fatal(err)
		}
		i, err := iss.Create(ctx, conv.Project{ID: row.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: p[0]}, actor, issues.CreateInput{Title: "Pieza de " + p[0]})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.AddIssue(ctx, b, row.ID, i.Number, actor); err != nil {
			t.Fatal(err)
		}
	}
	const path = "/equipo/tableros/1/csv"
	expect(t, e.get(t, "/equipo/tableros/1"), 200, "Descargar CSV", path+"?v=")
	all := filasCSV(t, e.get(t, path))
	if len(all) != 3 || all[0][0] != "Título" || all[0][1] != "Referencia" {
		t.Fatalf("quien lo ve todo: %q", all)
	}

	e.addUser(t, "beto", "", false)
	e.cookie = e.loginAs(t, "beto")
	w := e.get(t, path)
	if rows := filasCSV(t, w); len(rows) != 2 || rows[1][0] != "Pieza de acuario" || strings.Contains(w.Body.String(), "secreto") {
		t.Fatalf("quien solo lee lo público: %q", rows)
	}

	e.cookie = nil
	if w := e.get(t, path); w.Code == http.StatusOK {
		t.Fatalf("sin sesión: %d", w.Code)
	}
}
