package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// Encender los dos pasos con un token de agente anterior lleva a la lista; desde ahí el dueño le quita el acceso.
func TestSeguridadEnseñaYCortaLosTokensDeAgenteQueNoCumplen(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	ana, org := mustUser(t, e, "ana"), mustOrg(t, e)
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "Robot", ResponsibleOrgID: &org.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	raw, tok, err := tokens.New(e.pl, authz.New(e.q)).Create(ctx, accounts.Caller{Actor: authz.ActorOf(ana), IP: "203.0.113.1"},
		tokens.CreateInput{Owner: bot, Name: "despliegue", Permissions: []authz.Action{authz.ProjectRead}})
	if err != nil {
		t.Fatal(err)
	}
	e.activarTOTP(t)

	const page = "/orgs/equipo/seguridad"
	if b := expect(t, e.get(t, page), 200); strings.Contains(b, "Tokens de agente que no cumplen") {
		t.Fatal("sin ninguna política no hay sección")
	}
	w := e.cpost(t, page, url.Values{"exigir": {"si"}})
	expect(t, w, 303)
	if to := w.Header().Get("Location"); to != page+"#tokens-agente" {
		t.Fatalf("al encender, a la lista: %q", to)
	}
	b := expect(t, e.getAfter(t, page, w), 200, "Tokens de agente que no cumplen", "@robot", "despliegue", "Sin usar",
		"Emitido sin comprobar los dos pasos.", "1 token de agente emitido antes sigue entrando")
	if strings.Contains(b, raw) || strings.Contains(b, tok.Prefix) {
		t.Fatal("la página no enseña nada del valor del token")
	}

	expect(t, e.cpost(t, page+"/tokens-agente/"+tok.ID.String()+"/quitar", nil), 303)
	expect(t, e.get(t, page), 200, "Ningún token de agente entra sin haber pasado por lo que exige la organización.")
	if n := e.cuenta(t, `SELECT count(*) FROM api_token_org_cuts WHERE token_id = $1 AND org_id = $2`, tok.ID, org.ID); n != 1 {
		t.Fatalf("falta el recorte: %d", n)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE org_id = $1 AND action = 'token.org_access.removed'`, org.ID); n != 1 {
		t.Fatalf("falta en la auditoría: %d", n)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM api_tokens WHERE id = $1 AND revoked_at IS NULL`, tok.ID); n != 1 {
		t.Fatal("sin lista de proyectos no se revoca: puede valer en otras organizaciones")
	}
}
