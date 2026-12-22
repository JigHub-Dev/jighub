package autoria_test

import (
	"testing"
	"time"

	"jighub/internal/autoria"
	"jighub/internal/store"
)

// Quién puede darse por el carril sin vínculo ni fecha que lo desmienta: los de la organización, con llamarse igual; los de fuera,
// solo con algo suyo en el proyecto con autoría probada.
func TestDelCarrilAQuienEsDeFueraNoLeBastaElNombre(t *testing.T) {
	e := newEnv(t)
	other, err := e.q.CreateOrg(e.ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	agent := func(handle string, in store.CreateAgentParams) store.User {
		in.Handle, in.DisplayName = handle, handle
		u, err := e.q.CreateAgent(e.ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	role := func(u store.User) {
		t.Helper()
		if err := e.q.SetProjectUserRole(e.ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: e.proj.ID, UserID: &u.ID, Role: "maintainer"}); err != nil {
			t.Fatal(err)
		}
	}
	backed := func(name string, u store.User, change time.Time, want bool) {
		t.Helper()
		got, err := autoria.DelCarril(e.ctx, e.q, e.org.ID, e.proj.ID, u.Handle, u, change)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s: del carril %v, se esperaba %v", name, got, want)
		}
	}

	eva, carla := e.user(t, "eva"), e.user(t, "carla")
	ofOutsider := agent("de-eva", store.CreateAgentParams{ResponsibleUserID: &eva.ID})
	ofOtherOrg := agent("de-otra", store.CreateAgentParams{ResponsibleOrgID: &other.ID})
	ofOrg := agent("de-acme", store.CreateAgentParams{ResponsibleOrgID: &e.org.ID})
	role(carla)
	ofCollaborator := agent("de-carla", store.CreateAgentParams{ResponsibleUserID: &carla.ID})
	// El rol no mete dentro al agente de otra organización.
	role(ofOtherOrg)

	now := time.Now()
	backed("persona de la organización", e.beto, now, true)
	backed("agente de quien es de la organización", e.robot, now, true)
	backed("agente de la organización", ofOrg, now, true)
	backed("persona con rol en el proyecto", carla, now, true)
	backed("agente de quien tiene rol", ofCollaborator, now, true)
	backed("persona de fuera, solo el nombre", eva, now, false)
	backed("agente de fuera, solo el nombre", ofOutsider, now, false)
	backed("agente de otra organización, solo el nombre", ofOtherOrg, now, false)
	backed("sin fecha del cambio, tampoco", ofOtherOrg, time.Time{}, false)

	// Abrir una propuesta o subirle una versión no prueba nada.
	e.sql(t, `INSERT INTO proposals (project_id, number, title, base_tx, author_kind, author_id, author_name)
		VALUES ($1, 1, 'x', 0, 'agent', $2, 'de-otra')`, e.proj.ID, ofOtherOrg.ID)
	backed("con propuesta abierta", ofOtherOrg, now, false)
	if err := autoria.RegistrarEnTronco(e.ctx, e.q, e.proj.ID, "propuesta-1", 3, ofOtherOrg.ID, ofOtherOrg.ID); err != nil {
		t.Fatal(err)
	}
	backed("con versión subida a la propuesta", ofOtherOrg, now, false)

	// Unida, sí.
	e.sql(t, "UPDATE proposals SET state = 'merged', merged_tx = 5, merged_by_id = $2 WHERE project_id = $1 AND number = 1", e.proj.ID, e.ana.ID)
	backed("con propuesta unida", ofOtherOrg, now, true)
	backed("la propuesta de otro no sirve", ofOutsider, now, false)

	// Con un cambio que jighub registró o que entró con su token.
	if err := autoria.Registrar(e.ctx, e.q, e.proj.ID, 7, ofOutsider.ID, e.ana.ID); err != nil {
		t.Fatal(err)
	}
	backed("con cambio probado", ofOutsider, now, true)
	backed("unir el cambio de otro no prueba nada", eva, now, false)

	// La prueba no tapa que el carril ya andaba antes de existir la cuenta.
	e.land(t, 1, "de-otra/sub", "")
	e.sql(t, "UPDATE trunk_index SET landed_at = now() - interval '1 hour' WHERE project_id = $1 AND tx = 1", e.proj.ID)
	backed("cuenta posterior al carril", ofOtherOrg, now, false)

	// El vínculo hecho a mano basta, para quien sea, y manda sobre lo demás.
	if _, err := e.q.CreateNameLinks(e.ctx, store.CreateNameLinksParams{OrgID: e.org.ID, Names: []string{"de-otra"}, UserID: ofOtherOrg.ID, CreatedBy: e.ana.ID}); err != nil {
		t.Fatal(err)
	}
	backed("con vínculo", ofOtherOrg, now, true)
}
