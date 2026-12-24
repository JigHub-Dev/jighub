package api_test

// Los 403 de un token mandan al sitio que sirve: no piden un rol que ya se tiene ni unos ajustes donde el agente no está.

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestElTokenLimitadoNoPideUnRolQueYaSeTiene(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	f.ownerToken(t, authz.OrgWebhooks)
	bounded, _, err := f.tok.Create(context.Background(), f.caller(f.ana), tokensIn(f.ana, f.pub.ID, authz.OrgWebhooks))
	if err != nil {
		t.Fatal(err)
	}
	code, obj, _, _ := f.get(orgHooks, bounded)
	msg, d := errDetails(obj)
	if code != 403 || d["reason"] != "token_scope" || !strings.Contains(msg, "limitado a algunos proyectos") ||
		!strings.Contains(msg, "/ajustes/tokens") || strings.Contains(msg, "hace falta el rol") {
		t.Fatalf("%d %v", code, obj)
	}
}

func TestElNoDeUnAgenteDeOrganizacionMandaALaOrganizacion(t *testing.T) {
	f := setup(t)
	f.ownerToken(t, authz.ProjectRead)
	bot, err := f.q.CreateAgent(context.Background(), store.CreateAgentParams{Handle: "bot-acme", DisplayName: "Bot de Acme",
		ResponsibleOrgID: &f.org.ID, CreatedBy: &f.ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	code, obj, _, _ := f.get("/api/v1/user", f.token(t, bot, f.ana, authz.ProjectRead))
	if msg, _ := errDetails(obj); code != 403 || !strings.Contains(msg, "/orgs/acme/agentes/bot-acme") {
		t.Fatalf("%d %v", code, obj)
	}
}
