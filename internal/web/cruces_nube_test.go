package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Colaborar entre organizaciones con la seguridad por filas puesta (derivar_nube_test.go): bea, de «acme», deriva el proyecto
// público equipo/jig y propone al original (traer lo nuevo está en aldia_test.go). No es de «equipo» y no gana nada en él.

// forked deriva y devuelve el derivado.
func (e *deriveEnv) forked(t *testing.T, cut string) store.Project {
	t.Helper()
	w := e.cpost(t, "/equipo/jig/derivar", url.Values{"org": {"acme"}, "nombre": {"jig-bea"}, "corte": {cut}})
	expect(t, w, 303)
	p, err := e.q.GetProject(context.Background(), store.GetProjectParams{OrgID: e.acme.ID, Slug: "jig-bea"})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// tree pone lo que el jigd de juguete tiene en un proyecto y un @N («proyecto:N:ruta»).
func tree(files map[string]string) {
	lastJigd.mu.Lock()
	defer lastJigd.mu.Unlock()
	lastJigd.at = files
}

func (e *deriveEnv) visibility(t *testing.T, p store.Project, v string) {
	t.Helper()
	if _, err := e.q.SetProjectVisibility(context.Background(), store.SetProjectVisibilityParams{ID: p.ID, Visibility: v}); err != nil {
		t.Fatal(err)
	}
}

func (e *deriveEnv) member(t *testing.T, handle string) {
	t.Helper()
	u := e.addUser(t, handle, "", false)
	equipo := mustOrg(t, e.env)
	if err := e.q.AddOrgMember(context.Background(), store.AddOrgMemberParams{OrgID: equipo.ID, UserID: u.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
}

func unseen(t *testing.T, text string, secrets ...string) {
	t.Helper()
	for _, s := range secrets {
		if strings.Contains(text, s) {
			t.Errorf("no debía verse %q", s)
		}
	}
}

func TestDerivadosDeOtraOrganizacion(t *testing.T) {
	e := newDeriveEnv(t)
	fork := e.forked(t, "")
	// El derivado enseña su origen aunque sea de otra organización.
	expect(t, e.get(t, "/acme/jig-bea/derivados"), 200, `href="/equipo/jig"`)
	// Privado: el original no lo enseña a quien no puede verlo.
	e.cookie = nil
	unseen(t, body(e.get(t, "/equipo/jig/derivados")), "jig-bea")
	e.visibility(t, fork, "public")
	expect(t, e.get(t, "/equipo/jig/derivados"), 200, "/acme/jig-bea")
}

func TestProponerDesdeElDerivadoDeOtraOrganizacion(t *testing.T) {
	e := newDeriveEnv(t)
	ctx := context.Background()
	fork := e.forked(t, "")
	tree(map[string]string{"acme.jig-bea:3:a.go": "x\n", "acme.jig-bea:5:a.go": "y\n", "jig:3:a.go": "x\n"})
	expect(t, e.get(t, "/equipo/jig/propuestas/nueva?derivado=acme/jig-bea"), 200, "acme/jig-bea")
	w := e.cpost(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Desde acme"}, "modo": {"derivado"}, "derivado": {fork.ID.String()}, "desde": {"3"}, "hasta": {"5"}})
	expect(t, w, 303)
	to := w.Header().Get("Location")
	if to != "/equipo/jig/propuestas/1" {
		t.Fatalf("propuesta: %s", to)
	}
	// Quien propone no gana ningún permiso en el original ni puede unir.
	bea := mustUser(t, e.env, "bea")
	var roles int
	if err := e.pl.QueryRow(ctx, `SELECT count(*) FROM project_roles WHERE project_id = $1 AND user_id = $2`, e.origin.ID, bea.ID).Scan(&roles); err != nil || roles != 0 {
		t.Errorf("roles de bea en el original: %d %v", roles, err)
	}
	// La web niega con un aviso y vuelve al proyecto (unir de verdad volvería a la propuesta); en JSON, 403. No se une nada.
	w = e.cpost(t, to+"/unir", url.Values{})
	expect(t, w, 303)
	if back := w.Header().Get("Location"); back != "/equipo/jig" {
		t.Errorf("unir sin permiso: %s", back)
	}
	r := httptest.NewRequest(http.MethodPost, origin+to+"/unir", nil)
	r.Header.Set("Accept", "application/json")
	r.Header.Set("Origin", origin)
	r.AddCookie(e.cookie)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	expect(t, rec, 403)
	var state string
	if err := e.pl.QueryRow(ctx, `SELECT state FROM proposals WHERE project_id = $1 AND number = 1`, e.origin.ID).Scan(&state); err != nil || state != "open" {
		t.Errorf("la propuesta debía seguir abierta: %q %v", state, err)
	}
	// Quien mantiene el original la ve, sin saber de qué proyecto privado vino.
	e.member(t, "caro")
	e.cookie = e.loginAs(t, "caro")
	w = e.get(t, to)
	expect(t, w, 200, "Desde acme", "desde otro proyecto")
	unseen(t, body(w), "acme/jig-bea")
}

func TestNoSeProponeDesdeLoAjeno(t *testing.T) {
	e := newDeriveEnv(t)
	ctx := context.Background()
	fork := e.forked(t, "")
	e.visibility(t, fork, "public")
	tree(map[string]string{"acme.jig-bea:3:a.go": "x\n", "acme.jig-bea:5:a.go": "y\n", "jig:3:a.go": "x\n"})
	e.addUser(t, "dani", "", false)
	e.cookie = e.loginAs(t, "dani")
	// dani ve el derivado público de bea, pero no es suyo: ni sale en la lista ni vale su identificador.
	unseen(t, body(e.get(t, "/equipo/jig/propuestas/nueva")), "acme/jig-bea")
	form := url.Values{"titulo": {"Ajeno"}, "modo": {"derivado"}, "derivado": {fork.ID.String()}, "desde": {"3"}, "hasta": {"5"}}
	expect(t, e.cpost(t, "/equipo/jig/propuestas", form), 422, "no es un derivado tuyo")
	// Un proyecto privado que no deriva de este tampoco sirve de fuente, ni para quien lo mantiene.
	other, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: e.acme.ID, Slug: "secreto", Name: "secreto", JigdProject: "acme.secreto", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	e.cookie = e.loginAs(t, "bea")
	form.Set("derivado", other.ID.String())
	expect(t, e.cpost(t, "/equipo/jig/propuestas", form), 422, "no es un derivado tuyo")
	var n int
	if err := e.pl.QueryRow(ctx, `SELECT count(*) FROM proposals WHERE project_id = $1`, e.origin.ID).Scan(&n); err != nil || n != 0 {
		t.Errorf("no debía crearse nada: %d %v", n, err)
	}
}

// El original se vuelve privado: el derivado no lo nombra, no trae nada más de él y no puede publicarse.
func TestOriginalQueSeVuelvePrivadoNoFiltra(t *testing.T) {
	e := newDeriveEnv(t)
	ctx := context.Background()
	fork := e.forked(t, "2")
	tree(map[string]string{"jig:2:a.go": "x\n", "jig:3:a.go": "secreto\n", "acme.jig-bea:3:a.go": "x\n"})
	e.visibility(t, e.origin, "private")
	for _, path := range []string{"/acme/jig-bea/derivados", "/acme/jig-bea/", "/acme/jig-bea/propuestas", "/acme/jig-bea/contribuir"} {
		w := e.get(t, path)
		expect(t, w, 200)
		unseen(t, body(w), `href="/equipo/jig`, "equipo/jig", "por delante", "Traer lo nuevo")
	}
	w := e.cpost(t, "/acme/jig-bea/traer", url.Values{"desde": {"2"}, "hasta": {"3"}})
	expect(t, w, 303)
	if to := w.Header().Get("Location"); to != "/acme/jig-bea/traer" {
		t.Errorf("traer de un privado ajeno: %s", to)
	}
	expect(t, e.cpost(t, "/acme/jig-bea/ajustes/visibilidad", url.Values{"visibilidad": {"public"}}), 303)
	p, err := e.q.GetProjectByID(ctx, fork.ID)
	if err != nil || p.Visibility != "private" {
		t.Errorf("el derivado no puede publicarse: %s %v", p.Visibility, err)
	}
	var n int
	if err := e.pl.QueryRow(ctx, `SELECT count(*) FROM proposals WHERE project_id = $1`, fork.ID).Scan(&n); err != nil || n != 0 {
		t.Errorf("no debía crearse nada: %d %v", n, err)
	}
}

// Lo que no es público no sale de su organización, ni para quien puede entrar cambios en él.
func TestDerivarLoPrivadoSoloDentro(t *testing.T) {
	e := newDeriveEnv(t)
	equipo := mustOrg(t, e.env)
	e.visibility(t, e.origin, "private")
	bea := mustUser(t, e.env, "bea")
	if err := e.q.AddOrgMember(context.Background(), store.AddOrgMemberParams{OrgID: equipo.ID, UserID: bea.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	if to := e.derive(t, "acme", "jig-bea"); to != "/equipo/jig/derivar" {
		t.Errorf("derivar lo privado a otra organización: %s", to)
	}
	e.nothingLeft(t)
	if len(lastJigd.copies) != 0 {
		t.Errorf("no se pide la copia: %v", lastJigd.copies)
	}
}

// La propuesta enlaza al derivado y muestra el rango de la versión que se mira; quien no puede ver el derivado no recibe nada de
// él, ni en la página ni en la lista; y si se borra, se dice sin enlazar.
func TestPropuestaEnlazaSuOrigen(t *testing.T) {
	e := newDeriveEnv(t)
	ctx := context.Background()
	fork := e.forked(t, "")
	tree(map[string]string{"acme.jig-bea:3:a.go": "x\n", "acme.jig-bea:5:a.go": "y\n", "acme.jig-bea:7:a.go": "z\n", "jig:3:a.go": "x\n"})
	const list, one = "/equipo/jig/propuestas", "/equipo/jig/propuestas/1"
	expect(t, e.cpost(t, list, url.Values{"titulo": {"Desde acme"}, "modo": {"derivado"}, "derivado": {fork.ID.String()}, "desde": {"3"}, "hasta": {"5"}}), 303)
	e.member(t, "caro")
	bea, caro := e.cookie, e.loginAs(t, "caro")

	links := func(from, to string) []string {
		return []string{`href="/acme/jig-bea"`, ">acme/jig-bea</a>", `href="/acme/jig-bea/cambio/` + from + `"`, `href="/acme/jig-bea/cambio/` + to + `"`}
	}
	// hidden: quien no ve el derivado no recibe su nombre, su dirección ni el rango, tampoco en atributos.
	hidden := func(want string) {
		t.Helper()
		for _, path := range []string{list, one, one + "/archivos", one + "/versiones"} {
			b := expect(t, e.get(t, path), 200)
			unseen(t, b, "jig-bea", "prop-origen-rango", "traído en la versión")
			if (path == list || path == one) && !strings.Contains(b, want) {
				t.Errorf("%s: falta %q", path, want)
			}
		}
	}
	shown := func(path string, wants ...string) string {
		t.Helper()
		return expect(t, e.get(t, path), 200, wants...)
	}

	shown(one, links("3", "5")...)
	shown(list, links("3", "5")...)
	for _, c := range []*http.Cookie{caro, nil} {
		e.cookie = c
		hidden("desde otro proyecto")
	}

	// Una versión de otro rango: manda el suyo.
	e.cookie = bea
	expect(t, e.cpost(t, one+"/actualizar", url.Values{"version": {"1"}, "modo": {"derivado"}, "derivado": {fork.ID.String()}, "desde": {"3"}, "hasta": {"7"}}), 303)
	for _, path := range []string{one, list} {
		unseen(t, shown(path, links("3", "7")...), `/acme/jig-bea/cambio/5"`, "traído en la versión")
	}
	// Una versión escrita aquí no trajo rango: se dice de cuál es el que se enseña.
	var base string // el @N de la versión de ahora: es el que llevaría el formulario
	if err := e.pl.QueryRow(ctx, `SELECT base_tx::text FROM proposals WHERE project_id = $1 AND number = 1`, e.origin.ID).Scan(&base); err != nil {
		t.Fatal(err)
	}
	expect(t, e.cpost(t, one+"/actualizar", url.Values{"version": {"2"}, "base": {base}, "modo": {"archivo"}, "ruta": {"a.go"}, "contenido": {"w\n"}}), 303)
	shown(one, append(links("3", "7"), "(traído en la versión 2)")...)

	if _, err := e.pl.Exec(ctx, `DELETE FROM projects WHERE id = $1`, fork.ID); err != nil {
		t.Fatal(err)
	}
	for _, c := range []*http.Cookie{bea, caro} {
		e.cookie = c
		hidden("desde un proyecto borrado")
	}
}
