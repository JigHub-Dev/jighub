package onboarding_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/onboarding"
	"jighub/internal/store"
)

// Un agente que crea desde una plantilla copia referencias y propiedades solo si él y quien responde por él pueden ajustar la
// plantilla y el proyecto nuevo. La plantilla y lo creado son internos: ahí el rol de la organización vale en los dos y entre los
// dos casos solo cambia project.settings en el token. En uno privado el agente no la lee y en el que crea queda de contribuidor.
func TestPlantillaPorUnAgenteCopiaAjustesSoloConPermiso(t *testing.T) {
	e := newEnv(t)
	prop := e.conAjustes(e.plantilla("base", authz.VisInternal))
	acc := accounts.New(e.svc.Pool, e.svc.Authz)
	bot, err := acc.CreateAgent(e.ctx, e.caller(e.owner), accounts.AgentInput{Handle: "bot-plantillas"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.UpsertOrgMember(e.ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: bot.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	crear := func(name string, extra ...authz.Action) onboarding.FromTemplate {
		perms := map[authz.Action]bool{authz.ProjectRead: true, authz.ProjectLand: true, authz.ProjectCreate: true, authz.OrgProjectCreate: true}
		for _, a := range extra {
			perms[a] = true
		}
		actor := authz.ActorOf(bot).WithToken(authz.TokenScope{ID: uuid.New(), Issuer: &e.owner.ID, Permissions: perms})
		res, err := e.svc.CreateFromTemplate(e.ctx, accounts.Caller{Actor: actor, IP: "203.0.113.7"}, onboarding.NewFromTemplate{Org: e.org,
			TemplateOrg: "acme", TemplateSlug: "base", Name: name, Visibility: authz.VisInternal})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	res := crear("sin-permiso")
	if _, links, value := e.heredado(res.Project, prop); links != 0 || value != "" || !strings.Contains(strings.Join(res.NotCopied, " "), "project.settings") {
		t.Errorf("sin permiso: referencias=%d propiedad=%q sin copiar=%v", links, value, res.NotCopied)
	}
	res = crear("con-permiso", authz.ProjectSettings)
	if _, links, value := e.heredado(res.Project, prop); links != 1 || value != "Núcleo" {
		t.Errorf("con permiso: referencias=%d propiedad=%q sin copiar=%v", links, value, res.NotCopied)
	}
}
