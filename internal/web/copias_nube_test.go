package web_test

import (
	"context"
	"net/url"
	"testing"

	"jighub/internal/store"
)

// Ataques contra la regla de las copias (migrations/20261231295000_tope_de_copias.sql), con la seguridad por filas puesta: una
// copia nunca es más visible que su original y lo que no es público no sale de su organización.

func (e *deriveEnv) visibilityOf(t *testing.T, p store.Project) string {
	t.Helper()
	got, err := e.q.GetProjectByID(context.Background(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got.Visibility
}

// copyOfCopy registra en acme una copia de la copia.
func (e *deriveEnv) copyOfCopy(t *testing.T, of store.Project) store.Project {
	t.Helper()
	ctx := context.Background()
	p, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: e.acme.ID, Slug: "jig-nieta", Name: "jig-nieta", JigdProject: "acme.jig-nieta", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectOrigin(ctx, store.SetProjectOriginParams{ID: p.ID, OriginProjectID: &of.ID}); err != nil {
		t.Fatal(err)
	}
	e.visibility(t, p, "public")
	return p
}

func (e *deriveEnv) raise(t *testing.T, p store.Project, v string) error {
	t.Helper()
	_, err := e.q.SetProjectVisibility(context.Background(), store.SetProjectVisibilityParams{ID: p.ID, Visibility: v})
	return err
}

func TestCopiasBajanConSuOriginal(t *testing.T) {
	e := newDeriveEnv(t)
	child := e.forked(t, "")
	e.visibility(t, child, "public")
	grandchild := e.copyOfCopy(t, child)
	accessMu.Lock()
	publicIn["jig"], publicIn["acme.jig-bea"], publicIn["acme.jig-nieta"] = true, true, true
	accessMu.Unlock()
	// Quien manda en el original lo hace privado desde la web: no manda en las copias, y bajan igual, también en jig.
	e.member(t, "caro")
	caro := mustUser(t, e.env, "caro")
	if _, err := e.pl.Exec(context.Background(), `UPDATE org_members SET role = 'owner' WHERE user_id = $1`, caro.ID); err != nil {
		t.Fatal(err)
	}
	e.cookie = e.loginAs(t, "caro")
	expect(t, e.cpost(t, "/equipo/jig/ajustes/visibilidad", url.Values{"visibilidad": {"private"}}), 303)
	if a, b := e.visibilityOf(t, child), e.visibilityOf(t, grandchild); a != "private" || b != "private" {
		t.Fatalf("copias: %s %s", a, b)
	}
	accessMu.Lock()
	defer accessMu.Unlock()
	if publicIn["acme.jig-bea"] || publicIn["acme.jig-nieta"] {
		t.Errorf("siguen públicas en jig: %v", publicIn)
	}
}

func TestCopiaNoSubeNiSeMudaNiSeLibraAlBorrar(t *testing.T) {
	e := newDeriveEnv(t)
	ctx := context.Background()
	child := e.forked(t, "")
	e.visibility(t, e.origin, "private")
	// Por la web quien mantiene la copia no la publica; la base tampoco deja por ningún otro camino.
	expect(t, e.cpost(t, "/acme/jig-bea/ajustes/visibilidad", url.Values{"visibilidad": {"public"}}), 303)
	if v := e.visibilityOf(t, child); v != "private" {
		t.Fatalf("publicada: %s", v)
	}
	for _, v := range []string{"public", "internal"} {
		if err := e.raise(t, child, v); err == nil {
			t.Errorf("subió a %s", v)
		}
	}
	// Mudarla a otra organización es sacar lo privado de la suya.
	if _, err := e.pl.Exec(ctx, `UPDATE projects SET org_id = $2, slug = 'mudada' WHERE id = $1`, child.ID, e.origin.OrgID); err == nil {
		t.Error("una copia de algo privado cambió de organización")
	}
	// Con el original borrado no queda libre.
	if _, err := e.pl.Exec(ctx, `DELETE FROM projects WHERE id = $1`, e.origin.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.raise(t, child, "public"); err == nil {
		t.Error("borrar el original liberó la copia")
	}
}

func TestBorrarLaCopiaIntermediaNoSueltaALaNieta(t *testing.T) {
	e := newDeriveEnv(t)
	child := e.forked(t, "")
	e.visibility(t, child, "public")
	grandchild := e.copyOfCopy(t, child)
	if _, err := e.pl.Exec(context.Background(), `DELETE FROM projects WHERE id = $1`, child.ID); err != nil {
		t.Fatal(err)
	}
	got, err := e.q.GetProjectByID(context.Background(), grandchild.ID)
	if err != nil || got.OriginProjectID == nil || *got.OriginProjectID != e.origin.ID {
		t.Fatalf("la nieta debía colgar del original: %+v %v", got.OriginProjectID, err)
	}
	e.visibility(t, e.origin, "private")
	if v := e.visibilityOf(t, grandchild); v != "private" {
		t.Errorf("la nieta: %s", v)
	}
}

// Ni registrando el origen a mano (la copia hecha fuera y adoptada) sale de su organización algo que no es público.
func TestAdoptarUnaCopiaDeLoPrivadoDeOtraOrganizacion(t *testing.T) {
	e := newDeriveEnv(t)
	ctx := context.Background()
	e.visibility(t, e.origin, "private")
	p, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: e.acme.ID, Slug: "robada", Name: "robada", JigdProject: "acme.robada", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectOrigin(ctx, store.SetProjectOriginParams{ID: p.ID, OriginProjectID: &e.origin.ID}); err == nil {
		t.Error("se registró una copia de algo privado de otra organización")
	}
}

// El ataque tal como se encontró: alguien de fuera con permiso de entrar cambios en un proyecto privado lo deriva a su propia
// organización para publicarlo allí.
func TestColaboradorExternoNoSacaNiPublicaLoPrivado(t *testing.T) {
	e := newDeriveEnv(t)
	ctx := context.Background()
	e.visibility(t, e.origin, "private")
	bea := mustUser(t, e.env, "bea")
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: e.origin.OrgID, ProjectID: e.origin.ID, UserID: &bea.ID, Role: "contributor", CreatedBy: &bea.ID}); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/equipo/jig/"), 200) // entra: la negativa de abajo no es por no verlo
	if to := e.derive(t, "acme", "jig-bea"); to != "/equipo/jig/derivar" {
		t.Errorf("derivar lo privado a la organización propia: %s", to)
	}
	expect(t, e.cpost(t, "/acme/jig-bea/ajustes/visibilidad", url.Values{"visibilidad": {"public"}}), 404)
	e.nothingLeft(t)
	if len(lastJigd.copies) != 0 {
		t.Errorf("se pidió la copia a jig: %v", lastJigd.copies)
	}
}

// A pública, B copia privada, C copia de B: borrar B cuelga C de A, pero C puede llevar lo privado de B y no se libera nunca.
func TestLaNietaNoSeLiberaAlBorrarLaIntermediaPrivada(t *testing.T) {
	e := newDeriveEnv(t)
	ctx := context.Background()
	child := e.forked(t, "")
	p, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: e.acme.ID, Slug: "jig-nieta", Name: "jig-nieta", JigdProject: "acme.jig-nieta", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectOrigin(ctx, store.SetProjectOriginParams{ID: p.ID, OriginProjectID: &child.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pl.Exec(ctx, `DELETE FROM projects WHERE id = $1`, child.ID); err != nil {
		t.Fatal(err)
	}
	e.visibility(t, e.origin, "internal")
	e.visibility(t, e.origin, "public")
	if err := e.raise(t, p, "public"); err == nil {
		t.Error("el siguiente cambio del original liberó la nieta")
	}
}
