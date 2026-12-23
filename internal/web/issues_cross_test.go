package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// `otro#1` en «Dependencias» relaciona con otro proyecto; quien no lee ese proyecto no ve la dependencia ni el aviso de bloqueo.
func TestCrossDependencyWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "otro", Name: "Otro", JigdProject: "otro", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	jig, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: jig.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	for base, title := range map[string]string{"/equipo/jig/issues": "Espera fuera", "/equipo/otro/issues": "Plan reservado"} {
		if w := e.post(t, base, url.Values{"titulo": {title}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("crear %s: %d", title, w.Code)
		}
	}
	page := "/equipo/jig/issues/1"
	if w := e.post(t, page+"/dependencias", url.Values{"rel": {"bloqueado-por"}, "destino": {"otro#1"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("relacionar: %d", w.Code)
	}
	b := body(e.get(t, page))
	for _, want := range []string{"otro#1", "Plan reservado", ": 1 abierto", `href="/equipo/otro/issues/1"`} {
		if !strings.Contains(b, want) {
			t.Fatalf("la ficha no tiene %q", want)
		}
	}
	anon := body(e.anon(t, page))
	if !strings.Contains(anon, "Espera fuera") {
		t.Fatal("el issue público se ve sin cuenta")
	}
	for _, hidden := range []string{"otro#1", "Plan reservado", "/equipo/otro", ": 1 abierto"} {
		if strings.Contains(anon, hidden) {
			t.Fatalf("sin leer el otro no debe verse %q", hidden)
		}
	}
	if w := e.post(t, page+"/dependencias", url.Values{"rel": {"bloqueado-por"}, "quitar": {"otro#1"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("quitar: %d", w.Code)
	}
	if strings.Contains(body(e.get(t, page)), "Plan reservado") {
		t.Fatal("quitada, no sale")
	}
	// sub-issue de otro proyecto desde el padre, y el padre desde el hijo
	if w := e.post(t, page+"/hijos", url.Values{"agregar": {"otro#1"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("añadir sub-issue: %d", w.Code)
	}
	if b := body(e.get(t, page)); !strings.Contains(b, "otro#1") || !strings.Contains(b, "Plan reservado") {
		t.Fatal("el padre lista el sub-issue de fuera")
	}
	if anon := body(e.anon(t, page)); strings.Contains(anon, "Plan reservado") || strings.Contains(anon, "otro#1") || strings.Contains(anon, "sub-issues cerrados") {
		t.Fatal("sin leer el otro no se ve el sub-issue")
	}
	child := "/equipo/otro/issues/1"
	if b := body(e.get(t, child)); !strings.Contains(b, "sub-issue de") || !strings.Contains(b, "jig#1") {
		t.Fatal("el hijo enseña su padre de fuera")
	}
	if w := e.post(t, child+"/padre", url.Values{"quitar": {"jig#1"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("quitar padre: %d", w.Code)
	}
	if strings.Contains(body(e.get(t, page)), "Plan reservado") {
		t.Fatal("quitado el padre, el sub-issue no sale")
	}
}
