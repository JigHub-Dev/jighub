package web_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/community"
	"jighub/internal/store"
)

// seedDiscusiones deja discusiones en los proyectos de seedExplore: tres que deben salir buscando «windows», un texto que solo
// coincide con «instalador», y cuatro que no deben salir (en un proyecto privado, oculta, de las discusiones apagadas y de una cuenta bloqueada).
func seedDiscusiones(t *testing.T, e *env) (dora store.User) {
	t.Helper()
	ctx := context.Background()
	dora, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "dora", DisplayName: "Dora"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pl.Exec(ctx, `UPDATE projects SET discussions_on = true`); err != nil {
		t.Fatal(err)
	}
	svc := community.New(e.pl, e.q)
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	open := func(slug, title string) store.Discussion {
		p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: slug})
		if err != nil {
			t.Fatal(err)
		}
		d, err := svc.OpenDiscussion(ctx, community.NewDiscussion{Project: p, Author: dora, Category: "general", Title: title, IsMaintainer: true})
		if err != nil {
			t.Fatalf("abrir %q: %v", title, err)
		}
		return d
	}
	open("jig", "Instalador de Windows")
	open("otro", "Falla en Windows al compilar")
	open("sinlistar", "Windows sin listar")
	open("oculto", "Windows en un proyecto privado")
	hid := open("jig", "Hilo oculto de Windows")
	if _, err := e.pl.Exec(ctx, `UPDATE discussions SET hidden = true WHERE id = $1`, hid.ID); err != nil {
		t.Fatal(err)
	}
	d := open("jig", "Permisos")
	if _, err := e.pl.Exec(ctx, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, role, author_kind, author_name, body)
		VALUES ($1, 'discussion', $2, 'description', 'user', 'dora', 'El instalador necesita permisos de administrador.')`, d.ProjectID, "3"); err != nil {
		t.Fatal(err)
	}
	return dora
}

func TestBuscarDiscusionesYTemas(t *testing.T) {
	e := newEnv(t)
	seedExplore(t, e)
	seedDiscusiones(t, e)
	anon := &env{h: e.h, q: e.q}

	// Todo: discusiones y temas junto a lo de antes, con pestañas y recuentos por tipo.
	b := expect(t, anon.get(t, "/buscar?q=windows"), 200, "Discusiones", "Temas", "Instalador de Windows", "Falla en Windows al compilar", "Windows sin listar",
		`href="/equipo/jig/discusiones/1"`, `href="/equipo/otro/discusiones/1"`, `class="tab-n">3</span>`)
	for _, banned := range []string{"un proyecto privado", "Hilo oculto"} {
		if strings.Contains(b, banned) {
			t.Errorf("lo que quien mira no puede ver no aparece: %q", banned)
		}
	}
	// El texto largo también cuenta, y la discusión sale con un tramo de él.
	expect(t, anon.get(t, "/buscar?q=instalador&tipo=discusiones"), 200, "Instalador de Windows", "Permisos", "necesita permisos de administrador")
	// Temas: con su recuento de proyectos y enlace a su página; los privados y no listados no cuentan.
	expect(t, anon.get(t, "/buscar?q=agent&tipo=temas"), 200, `href="/?tema=agentes"`, "2 proyectos")
	expect(t, anon.get(t, "/buscar?q=rust"), 200, `href="/?tema=rust"`, "1 proyecto")
	// Una pestaña sin resultados lo dice y lleva a Todo; el texto de la búsqueda va escapado en las pestañas.
	expect(t, anon.get(t, "/buscar?q=rust&tipo=discusiones"), 200, "Nada de este tipo con", "Ver todo")
	expect(t, anon.get(t, "/buscar?q=a%26b%3Cx"), 200, `href="/buscar?q=a%26b%3Cx&amp;tipo=discusiones"`)
	// Un tipo desconocido cae en Todo.
	expect(t, anon.get(t, "/buscar?q=windows&tipo=nada"), 200, "Instalador de Windows")
}

func TestBuscarRespetaBloqueos(t *testing.T) {
	e := newEnv(t)
	seedExplore(t, e)
	dora := seedDiscusiones(t, e)
	ctx := context.Background()
	lector, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "lector", DisplayName: "Lector"})
	if err != nil {
		t.Fatal(err)
	}
	viewer := &env{h: e.h, q: e.q, cookie: e.loginAs(t, "lector")}
	expect(t, viewer.get(t, "/buscar?q=windows&tipo=discusiones"), 200, "Instalador de Windows")

	if err := community.New(e.pl, e.q).BlockUser(ctx, lector, dora); err != nil {
		t.Fatal(err)
	}
	b := expect(t, viewer.get(t, "/buscar?q=windows&tipo=discusiones"), 200, "Nada con")
	if strings.Contains(b, "Instalador de Windows") || strings.Contains(b, `class="tab-n">3</span>`) {
		t.Errorf("quien bloqueó a dora ni ve ni cuenta sus discusiones: %.600s", b)
	}
	// Quien no la bloqueó las sigue viendo.
	anon := &env{h: e.h, q: e.q}
	expect(t, anon.get(t, "/buscar?q=windows&tipo=discusiones"), 200, "Instalador de Windows")
}
