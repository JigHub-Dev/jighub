package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// El recordatorio de revisar accesos vigila también los de los agentes: un agente lo enciende, pero apagarlo es de una
// persona, aunque su token lleve org.access.review marcado. jh y MCP pasan por esta misma ruta.
func TestElAgenteNoApagaElRecordatorioDeAccesos(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.h = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, Accounts: f.acc, BaseURL: "https://hub.example.com"})
	for _, m := range []store.UpsertOrgMemberParams{
		{OrgID: f.org.ID, UserID: f.ana.ID, Role: "owner"},
		{OrgID: f.org.ID, UserID: f.bot.ID, Role: "contributor"},
	} {
		if err := f.q.UpsertOrgMember(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	bot := f.token(t, f.bot, f.ana, authz.OrgRead, authz.OrgAccessReview)
	ana := f.token(t, f.ana, f.ana, authz.OrgRead, authz.OrgAccessReview)
	const ruta = "/api/v1/orgs/acme/access-review/reminder"
	if code, obj, _ := f.send("PUT", ruta, bot, `{"remind":false}`); code != 403 || errCode(obj) != "forbidden" {
		t.Fatalf("el agente no apaga el recordatorio: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", ruta, bot, `{"remind":true}`); code != 200 {
		t.Fatalf("el agente sí lo enciende: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", ruta, ana, `{"remind":false}`); code != 200 {
		t.Fatalf("la persona lo apaga: %d %v", code, obj)
	}
}
