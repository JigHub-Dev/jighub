package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// El agente de una organización privada escribe dentro de ella y en ningún otro sitio: fuera recibe `agent_private_org`, sin
// que el mensaje la nombre.
func TestAPIAgenteDeOrganizacionPrivada(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.withCommunity()
	ctx := context.Background()
	org, err := f.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "qx-reservada", Name: "Qx Reservada SA", Private: true})
	if err != nil {
		t.Fatal(err)
	}
	own, err := f.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "qx-interno", Name: "Interno", JigdProject: "qx-interno", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	agent, err := f.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "qx-enviado", DisplayName: "Qx Enviado", ResponsibleOrgID: &org.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: f.ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: agent.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: own.ID, UserID: &agent.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	bot := f.token(t, agent, f.ana, authz.ProjectRead, authz.ProjectComment, authz.UserCommunity)

	outside := [][3]string{
		{"POST", "/api/v1/projects/acme/abierto/issues", `{"title":"desde fuera"}`},
		{"PUT", "/api/v1/users/beto/follow", ""},
		{"PUT", "/api/v1/orgs/acme/follow", ""},
	}
	for _, req := range outside {
		code, obj, _ := f.send(req[0], req[1], bot, req[2])
		if code != 403 || errCode(obj) != "agent_private_org" {
			t.Errorf("%s %s: %d %v", req[0], req[1], code, obj)
		}
		e, _ := obj["error"].(map[string]any)
		if msg, _ := e["message"].(string); strings.Contains(msg, "Reservada") || strings.Contains(msg, "qx-reservada") {
			t.Errorf("el rechazo nombra la organización: %q", msg)
		}
	}
	// Retirar un vínculo propio no se frena.
	if code, obj, _ := f.send("DELETE", "/api/v1/users/beto/follow", bot, ""); code == 403 {
		t.Errorf("dejar de seguir: %d %v", code, obj)
	}
	// Dentro de su organización actúa como siempre.
	if code, obj, _ := f.send("POST", "/api/v1/projects/qx-reservada/qx-interno/issues", bot, `{"title":"en casa"}`); code != 201 {
		t.Errorf("en su organización: %d %v", code, obj)
	}
	// De lo que no puede leer no aprende nada: responde como lo que no existe.
	hc, hobj, _ := f.send("POST", "/api/v1/projects/acme/cerrado/issues", bot, `{"title":"x"}`)
	mc, mobj, _ := f.send("POST", "/api/v1/projects/acme/qx-ficticio/issues", bot, `{"title":"x"}`)
	if hc != mc || errCode(hobj) != errCode(mobj) {
		t.Errorf("privado ajeno: %d %v; inexistente: %d %v", hc, hobj, mc, mobj)
	}
}
