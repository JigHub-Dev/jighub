package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"jighub/internal/codesearch"
	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/store"
)

// globalEnv es newBusqEnv con tres proyectos indexados: equipo/jig y equipo/otro (de la dueña) y zzajena/zzoculto, privado y de
// una organización en la que no está. El jigd de juguete sirve lo mismo para los tres.
func globalEnv(t *testing.T) *env {
	t.Helper()
	repo := busqRepo(0)
	e := newBusqEnv(t, repo)
	ctx := context.Background()
	fj := fakejigd.New(t, repo)
	equipo, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	jig, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: equipo.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	ajena, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "zzajena", Name: "Zzajena"})
	if err != nil {
		t.Fatal(err)
	}
	projects := []store.Project{jig}
	for _, x := range []store.CreateProjectParams{
		{OrgID: equipo.ID, Slug: "otro", Name: "Otro", JigdProject: "otro", Visibility: "private"},
		{OrgID: ajena.ID, Slug: "zzoculto", Name: "Zzoculto", JigdProject: "zzoculto", Visibility: "private"},
	} {
		p, err := e.q.CreateProject(ctx, x)
		if err != nil {
			t.Fatal(err)
		}
		projects = append(projects, p)
	}
	for _, p := range projects {
		snap, err := codesearch.Walk(ctx, fj.Client, p.JigdProject, 2, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := (&codesearch.Indexer{DB: e.pl, Jigd: fj.Client}).Ensure(ctx, p.ID, p.JigdProject, snap); err != nil {
			t.Fatal(err)
		}
		if err := codesearch.SetState(ctx, e.pl, p.ID, codesearch.State{Tx: 2, Files: len(snap.Files)}); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

func TestBuscarCodigoEntreProyectos(t *testing.T) {
	e := globalEnv(t)

	b := expect(t, e.get(t, "/buscar/codigo?q=hola"), 200, "equipo/jig", "equipo/otro", "en 2 proyectos", "Se buscó en 2 proyectos",
		`href="/equipo/jig/archivo/@2/main.go#L7"`, `href="/equipo/otro/buscar?en=%402&amp;modo=texto&amp;q=hola"`)
	// Lo privado ajeno: ni el nombre, ni en las cifras de arriba.
	notContain(t, "privado ajeno", b, "zzoculto", "zzajena")

	// Pedirlo por su nombre responde igual que pedir uno que no existe.
	for _, q := range []string{"hola+org:zzajena", "hola+proyecto:zzajena/zzoculto", "hola+proyecto:zzajena/noexiste", "hola+org:noexiste"} {
		expect(t, e.get(t, "/buscar/codigo?q="+q), 200, "No hay proyectos donde buscar con esa consulta", "Se buscó en 0 proyectos")
	}
	// Seguir desde un nombre cualquiera no revela nada de lo que hay entre medias.
	b = expect(t, e.get(t, "/buscar/codigo?q=hola&desde=zzajena/"), 200)
	notContain(t, "desde", b, "zzoculto")

	b = expect(t, e.get(t, "/buscar/codigo?q=hola+proyecto:equipo/otro"), 200, "equipo/otro", "en 1 proyecto")
	notContain(t, "proyecto:", b, `href="/equipo/jig/archivo/`)

	// De cada proyecto salen 5 archivos; los demás, en la búsqueda del proyecto.
	expect(t, e.get(t, "/buscar/codigo?q=aguja"), 200, "40 archivos más con coincidencias", "90 coincidencias en 2 proyectos")

	// Sin la historia leída, agente: no da el proyecto por vacío en silencio.
	expect(t, e.get(t, "/buscar/codigo?q=hola+agente:ana+proyecto:equipo/otro"), 200, "no se miró entero")
	// La búsqueda del proyecto lee su historia; desde entonces se filtra por el último cambio y se dice quién y por qué.
	e.get(t, "/equipo/jig/buscar?modo=cambios&q=func+agente:ana")
	b = expect(t, e.get(t, "/buscar/codigo?q=func+agente:luis+proyecto:equipo/jig"), 200, "cambia a", `href="/equipo/jig/cambio/2"`)
	notContain(t, "agente:luis", b, "internal/web/b.go")
	expect(t, e.get(t, "/buscar/codigo?q=%28abc&re=1"), 200, "Falta cerrar un paréntesis")
	expect(t, e.get(t, "/buscar/codigo"), 200, "Buscar código")
	expect(t, e.get(t, "/buscar?q=hola"), 200, `href="/buscar/codigo?q=hola"`)
}

func TestBuscarCodigoSoloVeLoSuyo(t *testing.T) {
	e := globalEnv(t)
	ctx := context.Background()
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, beto.ID)
	b := expect(t, e.get(t, "/buscar/codigo?q=hola"), 200, "No hay proyectos donde buscar", "Se buscó en 0 proyectos")
	notContain(t, "sin acceso a nada", b, "equipo/jig", "equipo/otro", "zzoculto")

	// Sin sesión no se busca: a entrar.
	e.cookie = nil
	w := e.get(t, "/buscar/codigo?q=hola")
	if w.Code != http.StatusSeeOther || strings.Contains(body(w), "main.go") {
		t.Errorf("sin sesión: %d %s", w.Code, w.Header().Get("Location"))
	}
}

func TestBuscarCodigoSiNoLlegaATodosLoDice(t *testing.T) {
	e := globalEnv(t)
	wall := codesearch.GlobalWall
	codesearch.GlobalWall = 0 // no queda tiempo para leer la lista de archivos de ninguno
	defer func() { codesearch.GlobalWall = wall }()
	b := expect(t, e.get(t, "/buscar/codigo?q=hola"), 200, "Se acabó el tiempo", "Seguir en los siguientes proyectos", "desde=equipo%2Fjig",
		"Sin mirar", "Sin coincidencias en lo que se miró")
	notContain(t, "cortada", b, "zzoculto")

	// Con tiempo, un proyecto sin índice se nombra entre los que no se miraron.
	codesearch.GlobalWall = 30 * time.Second
	ctx := context.Background()
	equipo, _ := e.q.GetOrgBySlug(ctx, "equipo")
	if _, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: equipo.ID, Slug: "nuevo", Name: "Nuevo", JigdProject: "nuevo", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/buscar/codigo?q=hola"), 200, "todavía no tiene índice de búsqueda", "≥ 4 coincidencias en 2 proyectos")
	// El índice del tronco del proyecto nuevo aún no existe: no hay punta que pedir y la página sale igual.
}

// tronco: busca en la página del proyecto; sin proyecto: se dice qué falta.
func TestBuscarCodigoEnOtroTronco(t *testing.T) {
	e := globalEnv(t)
	w := e.get(t, "/buscar/codigo?q=hola+proyecto:equipo/otro+tronco:v1")
	if loc := w.Header().Get("Location"); w.Code != http.StatusSeeOther || loc != "/equipo/otro/buscar?modo=texto&q=hola&tronco=v1" {
		t.Errorf("%d %q", w.Code, loc)
	}
	expect(t, e.get(t, "/buscar/codigo?q=hola+tronco:v1"), 200, "tronco: va con un proyecto.")
}
