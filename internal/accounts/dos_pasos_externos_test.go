package accounts_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// «Exigir dos pasos» alcanza a los colaboradores externos, y solo en la organización que lo exige.
func TestPoliticaExigir2FAAlcanzaALosExternos(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	az := authz.New(e.q)
	reads := func(u store.User, p store.Project) bool {
		return az.Can(ctx, authz.ActorOf(u), authz.ProjectRead, authz.ProjectRes(p))
	}
	exigen := func(u store.User) int {
		rows, err := e.q.StrongAuthOrgsOf(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}

	public, err := e.svc.CreateProject(ctx, e.alta(e.maint), e.org, "sitio", "Sitio", "", "sitio", authz.VisPublic)
	if err != nil {
		t.Fatal(err)
	}
	other, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "otra", "Otra", false)
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := e.svc.CreateProject(ctx, e.caller(e.admin), other, "ajeno", "Ajeno", "", "ajeno", authz.VisPrivate)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.owner), e.proj, "fuera", authz.RoleContributor); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.admin), theirs, "fuera", authz.RoleContributor); err != nil {
		t.Fatal(err)
	}
	bot, err := e.svc.CreateAgent(ctx, e.caller(e.outsider), accounts.AgentInput{Handle: "bot-de-fuera"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.owner), e.proj, "bot-de-fuera", authz.RoleContributor); err != nil {
		t.Fatal(err)
	}
	nobody, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "nadie", DisplayName: "nadie"})
	if err != nil {
		t.Fatal(err)
	}
	if !reads(e.outsider, e.proj) || !reads(bot, e.proj) || exigen(e.outsider) != 0 {
		t.Fatal("con la política apagada el externo y su agente leen")
	}

	e.confirmTOTP(t, e.owner)
	if err := e.svc.SetStrongAuth(ctx, e.caller(e.owner), e.org, true); err != nil {
		t.Fatal(err)
	}

	// Sin factor: fuera de todo lo de la organización, él, su token y su agente.
	if reads(e.outsider, e.proj) || reads(e.outsider, public) {
		t.Fatal("el externo sin factor no abre nada de la organización")
	}
	tok := authz.TokenScope{Permissions: map[authz.Action]bool{authz.ProjectRead: true}}
	if az.Can(ctx, authz.ActorOf(e.outsider).WithToken(tok), authz.ProjectRead, authz.ProjectRes(e.proj)) {
		t.Fatal("tampoco con un token")
	}
	if reads(bot, e.proj) {
		t.Fatal("ni su agente")
	}
	if exigen(e.outsider) != 1 {
		t.Fatal("la organización cuenta para no dejarle quitar su último factor")
	}
	// Ni fuera de su cuenta ni de lo que no es de esa organización.
	if !reads(e.outsider, theirs) {
		t.Fatal("lo de otra organización no cambia")
	}
	if _, err := e.svc.CreateAgent(ctx, e.caller(e.outsider), accounts.AgentInput{Handle: "otro-bot"}); err != nil {
		t.Fatalf("su cuenta sigue funcionando: %v", err)
	}
	// Quien no es miembro ni colaborador sigue leyendo lo público.
	if !reads(nobody, public) || exigen(nobody) != 0 {
		t.Fatal("a quien no tiene nada en la organización no le alcanza")
	}

	// Los dueños ven al externo en el informe; la dueña de otra organización, no.
	rep, err := e.svc.StrongAuthReport(ctx, e.caller(e.owner), e.org)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Outside) != 1 || rep.Outside[0].User.Handle != "fuera" || rep.Outside[0].Complies() || rep.Agents != 1 {
		t.Fatalf("informe de externos: %+v (agentes %d)", rep.Outside, rep.Agents)
	}
	if err := e.svc.AddMember(ctx, e.caller(e.admin), other, "nadie", authz.RoleOwner); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AnswerOwnership(ctx, e.caller(nobody), other, true); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.StrongAuthReport(ctx, e.caller(nobody), e.org)
	wantKind(t, err, accounts.KindForbidden, "la dueña de otra organización no ve quién cumple en esta")

	// Con un factor, entra; y su agente con él.
	e.confirmTOTP(t, e.outsider)
	if !reads(e.outsider, e.proj) || !reads(e.outsider, public) || !reads(bot, e.proj) {
		t.Fatal("al cumplir vuelve a entrar, y su agente")
	}

	// Al perder el acceso deja de ser externo: la política ya no le alcanza.
	if _, err := e.pool.Exec(ctx, `DELETE FROM user_totp WHERE user_id = $1`, e.outsider.ID); err != nil {
		t.Fatal(err)
	}
	if reads(e.outsider, public) {
		t.Fatal("sin factor otra vez, fuera")
	}
	e.vence(t, e.outsider, e.proj)
	if !reads(e.outsider, public) || reads(e.outsider, e.proj) || exigen(e.outsider) != 0 {
		t.Fatal("con el acceso vencido lee lo público como cualquiera y nada lo ata a la organización")
	}
}
