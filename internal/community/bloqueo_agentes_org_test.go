package community_test

import (
	"testing"

	"jighub/internal/store"
)

// Bloquear a un agente de una organización de fuera bloquea a sus otros agentes; a las personas y a los de otras, no.
func TestBloquearAUnAgenteBloqueaALosDeSuOrganizacion(t *testing.T) {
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
	if err := e.q.BlockProjectUser(e.ctx, store.BlockProjectUserParams{ProjectID: e.proj.ID, UserID: uno.ID, Reason: "ruido", CreatedBy: &e.ana.ID}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		u    store.User
		want bool
	}{{uno, true}, {dos, true}, {casa, false}, {e.beto, false}, {e.bot, false}} {
		got, err := e.svc.BlockedInProject(e.ctx, e.proj.ID, c.u)
		if err != nil || got != c.want {
			t.Errorf("@%s: bloqueada = %v, quería %v (%v)", c.u.Handle, got, c.want, err)
		}
	}
}
