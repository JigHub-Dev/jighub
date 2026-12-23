package accounts_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

// Los privilegios de los miembros los cambia solo una persona dueña, rigen también para agentes y tokens y no salen de su
// organización.
func TestPrivilegiosDeLosMiembros(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	az := authz.New(e.q)
	other, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "otra", "Otra", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddMember(ctx, e.caller(e.admin), other, e.maint.Handle, authz.RoleMaintainer); err != nil {
		t.Fatal(err)
	}
	strict := accounts.MemberPrivilegesInput{OwnersCreateProjects: true, OwnersCreateTeams: true, MaxVisibility: authz.VisPrivate}

	wantKind(t, e.svc.SetMemberPrivileges(ctx, e.caller(e.maint), e.org, strict), accounts.KindForbidden, "un mantenedor no los fija")
	wantKind(t, e.svc.SetMemberPrivileges(ctx, e.conToken(e.owner, authz.OrgSettings), e.org, strict), accounts.KindForbidden, "un token tampoco")
	wantKind(t, e.svc.SetMemberPrivileges(ctx, e.caller(e.owner), other, strict), accounts.KindForbidden, "la dueña de una no toca otra")
	wantKind(t, e.svc.SetMemberPrivileges(ctx, e.caller(e.owner), e.org, accounts.MemberPrivilegesInput{MaxVisibility: authz.VisPublic}), accounts.KindInvalid, "public no es un tope")
	if err := e.svc.SetMemberPrivileges(ctx, e.caller(e.owner), e.org, strict); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, "SELECT count(*) FROM audit_events WHERE action = 'org.member_privileges.changed'"); n != 1 {
		t.Fatalf("auditoría: %d", n)
	}

	// Crear proyectos: ni el mantenedor, ni su token, ni su agente; sí la dueña y su agente.
	token := func(c accounts.Caller) authz.Actor { return c.Actor }
	bot := e.agenteDe(t, "bot-mante", e.maint)
	ownerBot := e.agenteDe(t, "bot-dueno", e.owner)
	res := authz.OrgRes(e.org.ID)
	for what, c := range map[string]struct {
		actor authz.Actor
		act   authz.Action
		want  bool
	}{
		"mantenedor":            {authz.ActorOf(e.maint), authz.OrgProjectCreate, false},
		"token del mantenedor":  {token(e.conToken(e.maint, authz.ProjectCreate)), authz.ProjectCreate, false},
		"agente del mantenedor": {token(e.conToken(bot, authz.ProjectCreate)), authz.ProjectCreate, false},
		"dueña":                 {authz.ActorOf(e.owner), authz.OrgProjectCreate, true},
		"agente de la dueña":    {token(e.conToken(ownerBot, authz.ProjectCreate)), authz.ProjectCreate, true},
	} {
		if got := az.Can(ctx, c.actor, c.act, res); got != c.want {
			t.Errorf("crear proyectos, %s: %v", what, got)
		}
	}
	if !az.Can(authz.ForBoards(ctx), authz.ActorOf(e.maint), authz.OrgProjectCreate, res) {
		t.Error("los mantenedores siguen editando tableros")
	}
	if !az.Can(ctx, authz.ActorOf(e.maint), authz.OrgProjectCreate, authz.OrgRes(other.ID)) {
		t.Error("la política de una organización no pasa a otra")
	}

	// Crear equipos.
	_, err = e.svc.CreateTeam(ctx, e.caller(e.maint), e.org, "frente", "", "")
	wantKind(t, err, accounts.KindForbidden, "un mantenedor no crea equipos")
	_, err = e.svc.CreateTeam(ctx, e.conToken(e.maint, authz.OrgTeams), e.org, "frente", "", "")
	wantKind(t, err, accounts.KindForbidden, "ni con un token")
	if _, err := e.svc.CreateTeam(ctx, e.caller(e.owner), e.org, "frente", "", ""); err != nil {
		t.Fatal(err)
	}

	// Visibilidad: el mantenedor es dueño del proyecto y aun así no lo abre; la dueña de la organización sí, y él lo cierra.
	_, err = e.svc.SetVisibility(ctx, e.caller(e.maint), e.proj, authz.VisInternal)
	wantKind(t, err, accounts.KindForbidden, "abrir queda para los dueños")
	opened, err := e.svc.SetVisibility(ctx, e.caller(e.owner), e.proj, authz.VisInternal)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetVisibility(ctx, e.caller(e.maint), opened, authz.VisPrivate); err != nil {
		t.Fatal("cerrar siempre se puede:", err)
	}
	if v, err := accounts.ClampMemberVisibility(ctx, e.q, authz.ActorOf(e.maint), e.org.ID, authz.VisPublic); err != nil || v != authz.VisPrivate {
		t.Fatalf("la visibilidad propuesta se rebaja: %q %v", v, err)
	}

	// Permiso base: lo que da ser miembro en lo interno se queda en lectura; el acceso dado a la persona no cambia.
	shared, err := e.svc.CreateProject(ctx, e.alta(e.owner), e.org, "comun", "Común", "", "comun", authz.VisInternal)
	if err != nil {
		t.Fatal(err)
	}
	onShared := authz.ProjectRes(shared)
	if !az.Can(ctx, authz.ActorOf(e.maint), authz.ProjectSettings, onShared) {
		t.Fatal("sin permiso base el mantenedor de la organización ajusta lo interno")
	}
	wantKind(t, e.svc.SetMemberPrivileges(ctx, e.caller(e.owner), e.org, accounts.MemberPrivilegesInput{BaseRole: "owner"}), accounts.KindInvalid, "owner no es un tope")
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.owner), shared, bot.Handle, authz.RoleContributor); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetMemberPrivileges(ctx, e.caller(e.owner), e.org, accounts.MemberPrivilegesInput{BaseRole: "reader"}); err != nil {
		t.Fatal(err)
	}
	if az.Can(ctx, authz.ActorOf(e.maint), authz.ProjectSettings, onShared) || az.Can(ctx, authz.ActorOf(e.maint), authz.ProjectLand, onShared) {
		t.Error("con permiso base de lectura ser miembro no deja escribir")
	}
	if az.Can(ctx, e.conToken(bot, authz.ProjectLand).Actor, authz.ProjectLand, onShared) {
		t.Error("su agente, con un acceso propio, tampoco pasa de lo que puede él")
	}
	if !az.Can(ctx, authz.ActorOf(e.maint), authz.ProjectRead, onShared) || !az.Can(ctx, authz.ActorOf(e.owner), authz.ProjectSettings, onShared) {
		t.Error("el miembro sigue leyendo y la dueña no cambia")
	}
	if !az.Can(ctx, authz.ActorOf(e.maint), authz.ProjectSettings, authz.ProjectRes(e.proj)) {
		t.Error("su acceso directo al privado no cambia")
	}
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.owner), shared, e.maint.Handle, authz.RoleContributor); err != nil {
		t.Fatal(err)
	}
	if !az.Can(ctx, authz.ActorOf(e.maint), authz.ProjectLand, onShared) {
		t.Error("el acceso directo suma sobre el permiso base")
	}

	// Gente de fuera: el dueño del proyecto que no lo es de la organización no la mete por ninguna vía; la dueña sí.
	link, _, err := e.svc.CreateProjectInvitation(ctx, e.caller(e.maint), e.proj, authz.RoleReader, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetMemberPrivileges(ctx, e.caller(e.owner), e.org, accounts.MemberPrivilegesInput{OwnersInviteOutside: true}); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.svc.SetProjectUserRole(ctx, e.caller(e.maint), e.proj, e.outsider.Handle, authz.RoleReader), accounts.KindForbidden, "rol directo a alguien de fuera")
	_, _, err = e.svc.CreateProjectInvitation(ctx, e.caller(e.maint), e.proj, authz.RoleReader, "")
	wantKind(t, err, accounts.KindForbidden, "enlace nuevo")
	_, err = e.svc.AcceptInvitation(ctx, e.caller(e.outsider), link)
	wantKind(t, err, accounts.KindForbidden, "enlace de antes de la política")
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.maint), e.proj, e.reader.Handle, authz.RoleReader); err != nil {
		t.Fatal("a un miembro sí:", err)
	}
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.maint), e.proj, bot.Handle, authz.RoleReader); err != nil {
		t.Fatal("y a su agente:", err)
	}
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.owner), e.proj, e.outsider.Handle, authz.RoleReader); err != nil {
		t.Fatal("la dueña invita:", err)
	}

	// Sin restricciones, todo como antes.
	if err := e.svc.SetMemberPrivileges(ctx, e.caller(e.owner), e.org, accounts.MemberPrivilegesInput{}); err != nil {
		t.Fatal(err)
	}
	if !az.Can(ctx, authz.ActorOf(e.maint), authz.OrgProjectCreate, res) {
		t.Error("al quitar la política el mantenedor vuelve a crear")
	}
}
