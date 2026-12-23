package community_test

import (
	"testing"

	"jighub/internal/community"
	"jighub/internal/store"
)

// El bloqueo de una organización a un agente de otra alcanza a los demás agentes de esa otra; a las personas y a los de
// casa, no.
func TestBloqueoDeOrganizacionAlcanzaALosAgentesDeLaOtra(t *testing.T) {
	e := newEnv(t)
	other, err := e.q.CreateOrg(e.ctx, store.CreateOrgParams{Slug: "fuera", Name: "Fuera"})
	if err != nil {
		t.Fatal(err)
	}
	bot := func(handle string, org store.Organization) store.User {
		t.Helper()
		u, err := e.q.CreateAgent(e.ctx, store.CreateAgentParams{Handle: handle, DisplayName: handle, ResponsibleOrgID: &org.ID})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	uno, dos, casa := bot("fuera-uno", other), bot("fuera-dos", other), bot("casa", e.org)
	if err := e.svc.BlockInOrg(e.ctx, e.ana, e.org, uno, "Ruido repetido."); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		u    store.User
		want bool
	}{{uno, true}, {dos, true}, {casa, false}, {e.beto, false}, {e.bot, false}} {
		_, got, err := e.svc.OrgBlockOf(e.ctx, e.org.ID, c.u)
		if err != nil || got != c.want {
			t.Errorf("@%s: bloqueada = %v, quería %v (%v)", c.u.Handle, got, c.want, err)
		}
	}
	if err := e.svc.CheckOrgBlock(e.ctx, e.proj, dos); community.GateCode(err) != community.CodeBlockedInOrg {
		t.Errorf("el otro agente de la organización también queda frenado: %v", err)
	}
}
