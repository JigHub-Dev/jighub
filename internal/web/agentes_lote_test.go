package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"jighub/internal/store"
)

// Varios agentes de un envío: cuenta, acceso, topes y token de cada uno; un nombre que no vale no crea ninguno.
func TestAltaDeVariosAgentes(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"nombres": {"bot-01..03\n-malo-"}, "con_token": {"1"}, "token_nombre": {"principal"}, "dias": {"7"},
		"permiso": {"project.read"}, "alcance": {"estos"}, "proyecto": {p.ID.String()}, "rol_proyecto": {"contributor"}, "por_hora": {"2"}}
	agents := func() int {
		return e.cuenta(t, `SELECT count(*) FROM users WHERE kind = 'agent' AND handle LIKE 'bot-%'`)
	}

	expect(t, e.get(t, "/ajustes/agentes-lote"), http.StatusOK, "Crear los agentes")
	expect(t, e.cpost(t, "/ajustes/agentes-lote", form), http.StatusUnprocessableEntity, "-malo-")
	if n := agents(); n != 0 {
		t.Fatalf("con un nombre malo se crearon %d", n)
	}

	form.Set("nombres", "bot-01..03, bot-02")
	expect(t, e.cpost(t, "/ajustes/agentes-lote", form), http.StatusOK, "3 tokens", "jh_agt_", "bot-03")
	if n := agents(); n != 3 {
		t.Fatalf("agentes: %d", n)
	}
	for _, h := range []string{"bot-01", "bot-02", "bot-03"} {
		id := mustUser(t, e, h).ID
		if n := e.cuenta(t, `SELECT count(*) FROM api_tokens WHERE user_id = $1 AND revoked_at IS NULL AND project_ids = ARRAY[$2::uuid]`, id, p.ID); n != 1 {
			t.Errorf("@%s: %d tokens del proyecto", h, n)
		}
		if n := e.cuenta(t, `SELECT count(*) FROM project_roles_live WHERE user_id = $1 AND project_id = $2 AND role = 'contributor'`, id, p.ID); n != 1 {
			t.Errorf("@%s sin acceso al proyecto", h)
		}
		if row, err := e.q.AgentLimitsGet(ctx, id); err != nil || row.PerHour == nil || *row.PerHour != 2 {
			t.Errorf("@%s sin tope: %+v (%v)", h, row, err)
		}
	}

	// Repetir el envío no crea otros: cada nombre dice por qué.
	expect(t, e.cpost(t, "/ajustes/agentes-lote", form), http.StatusOK, "no se creó")
	if n := agents(); n != 3 {
		t.Fatalf("al repetir quedaron %d agentes", n)
	}
}

// En una organización ajena no hay formulario ni envío.
func TestAltaDeVariosAgentesEnOrganizacionAjena(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	if _, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "beto", DisplayName: "Beto"}); err != nil {
		t.Fatal(err)
	}
	e.cookie = e.loginAs(t, "beto")
	if w := e.cpost(t, "/orgs/equipo/agentes-lote", url.Values{"nombres": {"intruso"}}); w.Code == http.StatusOK || w.Code == http.StatusSeeOther {
		t.Fatalf("crear en una organización ajena: %d", w.Code)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM users WHERE handle = 'intruso'`); n != 0 {
		t.Fatal("se creó un agente en una organización ajena")
	}
}
