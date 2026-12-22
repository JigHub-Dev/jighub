package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Colaboradores externos (docs/diseno/colaboradores-externos.md).

func TestColaboradoresExternosEnLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.activarTOTP(t) // sin un segundo factor no hay nada que confirmar
	ctx := context.Background()
	fuera := e.addUser(t, "carla", "", false)
	org := mustOrg(t, e)
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	// Un nombre que una hoja de cálculo tomaría por fórmula.
	e.sql(t, `UPDATE users SET display_name = '=1+1' WHERE id = $1`, fuera.ID)
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &fuera.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/orgs/equipo/externos"), 200, "@carla", "Pasar a miembro", "Quitar todo el acceso")
	csv := expect(t, e.get(t, "/orgs/equipo/externos.csv"), 200, "usuario,nombre,tipo", "carla", "'=1+1")
	if strings.Contains(csv, ",=1+1,") {
		t.Errorf("fórmula sin neutralizar: %s", csv)
	}
	quitar := "/orgs/equipo/externos/" + fuera.ID.String() + "/quitar"
	sigue := func() int { return e.cuenta(t, `SELECT count(*) FROM project_roles WHERE user_id = $1`, fuera.ID) }

	// Un miembro que no es dueño no la ve ni actúa.
	owner := e.cookie
	e.addUser(t, "beto", "maintainer", false)
	e.cookie = e.loginAs(t, "beto")
	expect(t, e.get(t, "/orgs/equipo/externos"), http.StatusForbidden, "Solo para dueños")
	expect(t, e.get(t, "/orgs/equipo/externos.csv"), http.StatusForbidden)
	expect(t, e.cpost(t, quitar, nil), http.StatusForbidden)

	// Sin confirmar hace poco, no se quita.
	e.cookie = e.sesionSinConfirmar(t, "ana")
	for _, path := range []string{quitar, "/orgs/equipo/externos/" + fuera.ID.String() + "/miembro"} {
		if b := body(e.cpost(t, path, url.Values{"rol": {"reader"}})); !strings.Contains(b, pideConfirmar) {
			t.Errorf("%s no pide confirmar: %.300s", path, b)
		}
	}
	if sigue() != 1 {
		t.Fatal("se le quitó el acceso sin permiso o sin confirmar")
	}

	e.cookie = owner
	expect(t, e.cpost(t, quitar, nil), http.StatusSeeOther)
	if sigue() != 0 {
		t.Fatal("el acceso sigue")
	}
	expect(t, e.get(t, "/orgs/equipo/externos"), 200, "No hay colaboradores externos")
}
