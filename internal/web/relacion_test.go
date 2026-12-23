package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Junto al autor va su relación con el proyecto, y solo lo que quien mira puede saber.
func TestAuthorRelationOnlySaysWhatTheViewerMayKnow(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	dueña := e.cookie
	ctx := context.Background()
	org := mustOrg(t, e)
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	mk := func(h string) store.User {
		u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	nora, lola := mk("nora"), mk("lola") // nora: solo cuenta; lola: mantenedora por acceso directo, sin ser de la organización
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &lola.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}

	e.sessionFor(t, nora.ID)
	deNora := e.cookie // una sesión por cuenta: sessionFor no puede repetirla
	expect(t, e.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"No arranca"}, "body": {"Falla al abrir."}}), 303)
	e.sessionFor(t, lola.ID)
	deLola := e.cookie
	expect(t, e.cpost(t, "/equipo/jig/issues/1/comentarios", url.Values{"body": {"¿Con qué versión?"}}), 303)
	e.cookie = deNora
	expect(t, e.cpost(t, "/equipo/jig/issues/1/comentarios", url.Values{"body": {"Con la última."}}), 303)
	e.cookie = dueña
	expect(t, e.cpost(t, "/equipo/jig/issues/1/comentarios", url.Values{"body": {"Lo miro."}}), 303)

	const (
		mantiene = `title="mantiene este proyecto"`
		colabora = `title="ya tiene cambios o propuestas unidas en este proyecto"`
		primera  = `title="es lo primero que escribe o propone en este proyecto"`
	)
	ver := func(quien, page string, want map[string]int) {
		t.Helper()
		for mark, n := range want {
			if got := strings.Count(page, mark); got != n {
				t.Errorf("%s: %s sale %d veces, quería %d", quien, mark, got, n)
			}
		}
	}
	page := func() string { return expect(t, e.get(t, "/equipo/jig/issues/1"), 200) }

	// Sin cuenta: la dueña de una organización pública sí; el acceso directo de lola no se dice. De nora, solo lo primero.
	anon := expect(t, e.anon(t, "/equipo/jig/issues/1"), 200)
	ver("sin cuenta", anon, map[string]int{mantiene: 1, primera: 2, colabora: 0})
	// Quien administra el proyecto ve los accesos.
	ver("dueña", page(), map[string]int{mantiene: 2, primera: 1})

	// Con un cambio suyo en el tronco, nora ha colaborado; revertido, ya no.
	land := `INSERT INTO trunk_index (project_id, tx, parent, kind, of_tx, agent, motive, task, folder, files, has_notes, landed_at)
		VALUES ($1, $2::bigint, $2::bigint - 1, $3, $4, 'jighub', 'm', 't', 'f', 1, false, now())`
	e.sql(t, land, p.ID, 900, "land", nil)
	e.sql(t, `INSERT INTO change_authorship (project_id, trunk, tx, author_id, source) VALUES ($1, '', 900, $2, 'jighub')`, p.ID, nora.ID)
	e.cookie = nil
	ver("con un cambio", page(), map[string]int{colabora: 2, primera: 1})
	e.sql(t, land, p.ID, 901, "revert", 900)
	ver("revertido", page(), map[string]int{colabora: 0, primera: 2})

	// Organización privada: quien colabora desde fuera no se entera de quién es de ella; lo suyo sí lo ve.
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	e.sql(t, `UPDATE organizations SET private = true WHERE id = $1`, org.ID)
	e.cookie = deLola
	ver("colaboradora externa", page(), map[string]int{mantiene: 1})
}

// Lo escrito en una sección apagada no le quita a nadie su «Primera vez»: nadie lo ve.
func TestAuthorRelationIgnoresDisabledSections(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	p := proyectoJig(t, e)
	e.sql(t, `UPDATE projects SET visibility = 'public' WHERE id = $1`, p)
	nora, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "nora", DisplayName: "nora"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, nora.ID)
	expect(t, e.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Hola"}, "texto": {"Llego."}}), 303)
	expect(t, e.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"No arranca"}, "body": {"Falla al abrir."}}), 303)

	const primera = `title="es lo primero que escribe o propone en este proyecto"`
	if strings.Contains(expect(t, e.anon(t, "/equipo/jig/issues/1"), 200), primera) {
		t.Error("con las discusiones encendidas, el issue no es lo primero suyo")
	}
	e.sql(t, `UPDATE projects SET discussions_on = false WHERE id = $1`, p)
	if !strings.Contains(expect(t, e.anon(t, "/equipo/jig/issues/1"), 200), primera) {
		t.Error("la discusión de una sección apagada sigue contando")
	}
}

// Paquetes no enlaza la lista de la organización a quien ella le daría 404.
func TestPaquetesNoEnlazaLaListaQueDa404(t *testing.T) {
	e := newEnv(t)
	const enlace = `href="/orgs/equipo/paquetes"`
	e.login(t)
	// Sin cuenta solo se ve un proyecto público; el de las pruebas nace privado.
	e.sql(t, `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`)
	expect(t, e.get(t, "/equipo/jig/paquetes"), 200, enlace)
	if strings.Contains(expect(t, e.anon(t, "/equipo/jig/paquetes"), 200), enlace) {
		t.Error("sin cuenta y sin paquetes no hay lista de la organización que enlazar")
	}
}
