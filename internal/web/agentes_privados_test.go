package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

type orgReservada struct {
	org   store.Organization
	owner store.User
	agent store.User
}

// seedOrgReservada crea una organización con un dueño (que queda con la sesión), un agente suyo con el perfil activado y un
// proyecto con la visibilidad pedida.
func seedOrgReservada(t *testing.T, e *env, visibility string) (orgReservada, store.Project) {
	t.Helper()
	ctx := context.Background()
	owner, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "qx-duena", DisplayName: "Dueña"})
	if err != nil {
		t.Fatal(err)
	}
	org, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "qx-reservada", Name: "Qx Reservada SA", Private: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: owner.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	p, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "qx-vitrina", Name: "Vitrina", JigdProject: "qx-vitrina", Visibility: visibility})
	if err != nil {
		t.Fatal(err)
	}
	agent, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "qx-enviado", DisplayName: "Qx Enviado", ResponsibleOrgID: &org.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetUserProfileFlags(ctx, store.SetUserProfileFlagsParams{ID: agent.ID, AgentPublic: true}); err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, owner.ID)
	return orgReservada{org: org, owner: owner, agent: agent}, p
}

// El agente de una organización que no se ve no existe para un tercero, aunque tenga el perfil activado.
func TestAgenteDeOrganizacionPrivada(t *testing.T) {
	e := newEnv(t)
	seedOrgReservada(t, e, "private")
	anon := &env{h: e.h, q: e.q}
	names := strings.NewReplacer("qx-enviado", "qx-nadie")
	for _, path := range []string{"/u/qx-enviado", "/u/qx-enviado.atom", "/u/qx-enviado/tarjeta.png"} {
		h, m := anon.get(t, path), anon.get(t, names.Replace(path))
		hb, mb := names.Replace(pageNonce.ReplaceAllString(body(h), "")), pageNonce.ReplaceAllString(body(m), "")
		if h.Code != 404 || m.Code != 404 || hb != mb {
			t.Errorf("%s: %d; lo inexistente: %d", path, h.Code, m.Code)
		}
		if strings.Contains(body(h), "Qx Reservada") {
			t.Errorf("%s nombra la organización", path)
		}
	}
	if b := body(anon.get(t, "/?q=qx-enviado")); strings.Contains(b, `href="/u/qx-enviado"`) {
		t.Error("la búsqueda lista al agente")
	}
	if b := body(anon.get(t, "/sitemap.xml")); strings.Contains(b, "/u/qx-enviado") {
		t.Error("el sitemap lista al agente")
	}
	// Quien lo administra sí lo ve, con la explicación y sin poder activar lo que no puede.
	expect(t, e.get(t, "/u/qx-enviado"), 200, "Crear un agente público")
}

// Declarar privada una organización se bloquea mientras tenga algo público, y después impide volver a tenerlo.
func TestDeclararOrganizacionPrivada(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	r, p := seedOrgReservada(t, e, "public")
	setOrgPrivate(t, e, "qx-reservada", false) // de partida es pública, con un proyecto y un agente a la vista
	declare := url.Values{"visibilidad": {"privada"}}
	private := func() bool {
		t.Helper()
		org, err := e.q.GetOrg(ctx, r.org.ID)
		if err != nil {
			t.Fatal(err)
		}
		return org.Private
	}
	expect(t, e.cpost(t, "/orgs/qx-reservada/visibilidad", declare), 200, "No se ha cambiado nada", "qx-reservada/qx-vitrina", "@qx-enviado")
	if private() {
		t.Fatal("se declaró privada con cosas públicas")
	}
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetUserProfileFlags(ctx, store.SetUserProfileFlagsParams{ID: r.agent.ID}); err != nil {
		t.Fatal(err)
	}
	expect(t, e.cpost(t, "/orgs/qx-reservada/visibilidad", declare), 303)
	if !private() {
		t.Fatal("no quedó declarada privada")
	}
	expect(t, e.cpost(t, "/qx-reservada/qx-vitrina/ajustes/visibilidad", url.Values{"visibilidad": {"public"}}), 303)
	if got, err := e.q.GetProjectByID(ctx, p.ID); err != nil || got.Visibility != "private" {
		t.Errorf("un proyecto de una organización privada quedó %q (%v)", got.Visibility, err)
	}
	expect(t, e.cpost(t, "/u/qx-enviado/ajustes", url.Values{"publico": {"on"}}), 303)
	if got, err := e.q.GetUser(ctx, r.agent.ID); err != nil || got.AgentPublic {
		t.Errorf("el agente de una organización privada quedó con perfil público (%v)", err)
	}
}
