package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/boards"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// Las gráficas cuentan solo lo que quien mira puede leer: lo de un proyecto ajeno no entra en ninguna cifra ni se menciona.
func TestBoardChartsWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	q := store.New(e.pl)
	org, err := q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	user, err := q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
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
	const path = "/equipo/tableros/1/graficas"
	expect(t, e.get(t, "/equipo/tableros/1"), 200, `href="`+path+`"`)
	expect(t, e.get(t, path+"?por=proyecto"), 200, "Reparto por Proyecto", "acuario", "secreto", "2 ítems, 0 cerrados")

	e.cookie = nil
	w := e.get(t, path+"?por=proyecto")
	if w.Code != http.StatusOK {
		t.Fatalf("tablero público sin sesión: %d", w.Code)
	}
	anon := body(w)
	if !strings.Contains(anon, "1 ítem, 0 cerrados") || !strings.Contains(anon, "acuario") {
		t.Fatalf("sin sesión: %s", anon[:min(len(anon), 800)])
	}
	for _, no := range []string{"secreto", "ítems ocultos", "ítem oculto"} {
		if strings.Contains(anon, no) {
			t.Fatalf("sin sesión asoma %q", no)
		}
	}
	// Un tablero que no se lee no tiene gráficas.
	if _, err := q.UpdateBoard(ctx, store.UpdateBoardParams{ID: b.ID, Title: b.Title, Visibility: "internal"}); err != nil {
		t.Fatal(err)
	}
	if w := e.get(t, path); w.Code != http.StatusNotFound {
		t.Fatalf("interno sin sesión: %d", w.Code)
	}
}
