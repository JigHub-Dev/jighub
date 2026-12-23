package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"
)

func TestPrivilegiosDeLosMiembrosDesdeLaWeb(t *testing.T) {
	e := newSubEnv(t) // ana, dueña de «equipo»
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")

	expect(t, e.get(t, "/orgs/equipo/reglas"), 200, "Privilegios de los miembros", "Guardar los privilegios")
	expect(t, e.cpost(t, "/orgs/equipo/reglas/miembros", url.Values{"solo_duenos_proyectos": {"si"}, "tope_miembros": {"private"}}), http.StatusSeeOther)
	p, err := e.q.GetOrgMemberPrivileges(ctx, org.ID)
	if err != nil || !p.OwnersCreateProjects || p.OwnersCreateTeams || p.MaxVisibility != "private" {
		t.Fatalf("no se guardó: %+v %v", p, err)
	}
}
