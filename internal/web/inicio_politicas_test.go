package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// El refresco de Inicio lee por adelantado, con los proyectos, lo que preguntan las políticas de la organización: cada una le
// sigue escondiendo lo suyo a quien deja fuera, y al quitarla vuelve.
func TestElRefrescoDeInicioRespetaLasPoliticas(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	lastJigd.mu.Lock()
	lastJigd.hook = func(op string, args map[string]any) (any, *jigd.Error, bool) {
		if op == "verify_status" {
			return map[string]any{"enabled": true, "tip": 3, "incident": map[string]any{"id": 1, "opened_ms": time.Now().Add(-time.Hour).UnixMilli(), "summary": "pieza-que-falla"}}, nil, true
		}
		return nil, nil, false
	}
	lastJigd.mu.Unlock()

	leo, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "leo", DisplayName: "Leo"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(context.Background(), store.AddOrgMemberParams{OrgID: mustOrg(t, e).ID, UserID: leo.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	e.lectorDeJig(t, leo.ID)
	e.sessionFor(t, leo.ID)
	ve := func(estado string, quiere bool) {
		t.Helper()
		if got := expect(t, e.get(t, "/?trozo=arriba"), http.StatusOK); strings.Contains(got, "pieza-que-falla") != quiere {
			t.Errorf("%s: ve lo del proyecto = %v, y tocaba %v", estado, !quiere, quiere)
		}
	}
	ve("sin reglas", true)
	e.sql(t, `UPDATE sessions SET created_at = now() - interval '3 hours', confirmed_at = now() - interval '3 hours'`)
	for _, regla := range []struct{ estado, pone, quita string }{
		{"exige dos pasos", `UPDATE organizations SET require_strong_auth = true`, `UPDATE organizations SET require_strong_auth = false`},
		{"exige SSO", `UPDATE organizations SET require_sso = true`, `UPDATE organizations SET require_sso = false`},
		{"sesión más vieja de lo que admite", `UPDATE organizations SET session_max_hours = 2`, `UPDATE organizations SET session_max_hours = 0`},
		{"fuera de las redes", `INSERT INTO org_networks (org_id, cidrs) SELECT id, ARRAY['10.0.0.0/8'] FROM organizations`, `DELETE FROM org_networks`},
	} {
		e.sql(t, regla.pone)
		ve(regla.estado, false)
		e.sql(t, regla.quita)
		ve("sin la regla «"+regla.estado+"»", true)
	}
}
