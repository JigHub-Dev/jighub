package web_test

// Los atajos de /dispositivo para proponer cambios: la lista exacta que marca cada uno (ni entrar al tronco, ni aprobar, ni
// administrar) y que aprobar se sigue comprobando igual.

import (
	"context"
	"net/url"
	"slices"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/oauthsrv"
	"jighub/internal/store"
)

func TestDispositivoAtajosParaProponer(t *testing.T) {
	e := newDeviceEnv(t)
	ctx := context.Background()
	abierto, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: e.acme.ID, Slug: "abierto", Name: "abierto", JigdProject: "abierto", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "dani", DisplayName: "dani"}); err != nil {
		t.Fatal(err)
	}
	e.as(t, "dani")
	m := nuevaMaquina(t, "203.0.113.90")
	_, user := e.begin(t, m, "jighub-terminal")
	code := url.Values{"user_code": {user}}

	b := expect(t, e.cpost(t, "/dispositivo", code), 200, "Para proponer cambios", "Para proponer desde un derivado")
	if len(marcados(b)) != 0 || marcado(b, "proyecto", abierto.ID.String()) || marcado(b, "alcance", "todo") {
		t.Fatal("sin pulsar un atajo no viene nada marcado")
	}

	for _, c := range []struct {
		atajo, proyecto string
		quiero          []string
		todos           bool
	}{
		{"proponer", "acme/abierto", []string{"project.comment", "project.propose"}, false},
		{"proponer", origin + "/ACME/abierto/propuestas", []string{"project.comment", "project.propose"}, false},
		{"derivar", "", []string{"project.comment", "project.propose", "project.create"}, true},
	} {
		b = expect(t, e.cpost(t, "/dispositivo", url.Values{"user_code": {user}, "marcar": {c.atajo}, "proyecto_nombre": {c.proyecto}}), 200)
		if got := marcados(b); !slices.Equal(got, c.quiero) {
			t.Fatalf("%s marcó %v", c.atajo, got)
		}
		if marcado(b, "alcance", "todo") != c.todos || marcado(b, "proyecto", abierto.ID.String()) != (c.proyecto != "") {
			t.Fatalf("%s %q: proyectos mal marcados", c.atajo, c.proyecto)
		}
		for _, p := range c.quiero {
			if !slices.ContainsFunc(oauthsrv.TerminalPermissions, func(a authz.Action) bool { return string(a) == p }) {
				t.Fatalf("%s no es de los que la pantalla ofrece", p)
			}
		}
	}

	// Escribir un proyecto que no se ve no lo marca ni lo enseña.
	b = expect(t, e.cpost(t, "/dispositivo", url.Values{"user_code": {user}, "marcar": {"proponer"}, "proyecto_nombre": {"acme/secreto"}}), 200, "No ves ningún proyecto")
	if marcado(b, "proyecto", e.secreto.ID.String()) || marcado(b, "proyecto", abierto.ID.String()) {
		t.Fatal("marcó un proyecto que no se escribió o no se ve")
	}
	grants := func() int { return e.cuenta(t, `SELECT count(*) FROM oauth_grants WHERE jkt <> ''`) }
	if grants() != 0 {
		t.Fatal("un atajo no aprueba nada")
	}

	// Aprobar se comprueba como siempre: ni un proyecto ajeno ni un permiso inventado entran.
	aprobar := url.Values{"user_code": {user}, "alcance": {"algunos"}, "permiso": {"project.comment", "project.propose", "project.delete"}, "proyecto": {e.secreto.ID.String()}}
	if w := e.cpost(t, "/dispositivo/aprobar", aprobar); w.Code == 200 || grants() != 0 {
		t.Fatalf("aprobó un proyecto que no ve: %d", w.Code)
	}
	aprobar.Set("proyecto", abierto.ID.String())
	expect(t, e.cpost(t, "/dispositivo/aprobar", aprobar), 200, "Terminal conectada")
	var scopes []string
	if err := e.pl.QueryRow(ctx, `SELECT scopes FROM oauth_grants WHERE jkt <> ''`).Scan(&scopes); err != nil {
		t.Fatal(err)
	}
	slices.Sort(scopes)
	if !slices.Equal(scopes, []string{"project.comment", "project.propose", "project.read", "user.read"}) {
		t.Fatalf("la sesión quedó con %v", scopes)
	}
}
