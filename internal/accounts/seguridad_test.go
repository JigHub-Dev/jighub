package accounts_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// confirmTOTP deja a la cuenta con un TOTP confirmado sin pasar por la app (la prueba del servicio de dos pasos cubre el alta).
func (e *env) confirmTOTP(t *testing.T, u store.User) {
	t.Helper()
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `INSERT INTO user_totp (user_id, secret_sealed, confirmed_at) VALUES ($1, '\x00', now())`, u.ID); err != nil {
		t.Fatal(err)
	}
}

func (e *env) addPasskey(t *testing.T, u store.User) {
	t.Helper()
	if err := e.q.AddCredential(context.Background(), store.AddCredentialParams{CredentialID: []byte("cred-" + u.Handle), UserID: u.ID, Name: "llave", Credential: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
}

func TestPoliticaExigir2FA(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	az := authz.New(e.q)
	read := func(u store.User) bool {
		return az.Can(ctx, authz.ActorOf(u), authz.ProjectRead, authz.ProjectRes(e.proj))
	}

	// Apagada por defecto: nadie nota nada.
	if org, _ := e.q.GetOrgBySlug(ctx, "acme"); org.RequireStrongAuth {
		t.Fatal("la política arranca apagada")
	}
	if !read(e.owner) {
		t.Fatal("con la política apagada el dueño lee")
	}

	// Solo dueños la tocan, y quien la enciende debe cumplirla él mismo.
	wantKind(t, e.svc.SetStrongAuth(ctx, e.caller(e.maint), e.org, true), accounts.KindForbidden, "un mantenedor no la enciende")
	wantKind(t, e.svc.SetStrongAuth(ctx, e.caller(e.owner), e.org, true), accounts.KindInvalid, "el dueño sin factor no la enciende")
	e.confirmTOTP(t, e.owner)
	if err := e.svc.SetStrongAuth(ctx, e.caller(e.owner), e.org, true); err != nil {
		t.Fatal(err)
	}
	org, _ := e.q.GetOrgBySlug(ctx, "acme")
	if !org.RequireStrongAuth {
		t.Fatal("quedó encendida")
	}

	// Quien no cumple queda fuera de todo lo de la organización; quien cumple, no.
	if !read(e.owner) {
		t.Fatal("el dueño con TOTP sigue leyendo")
	}
	if read(e.maint) {
		t.Fatal("un mantenedor sin factor no abre el proyecto")
	}
	if az.Can(ctx, authz.ActorOf(e.maint), authz.OrgRead, authz.OrgRes(e.org.ID)) {
		t.Fatal("ni la organización")
	}
	if vis, _ := az.VisibleProjects(ctx, authz.ActorOf(e.maint)); len(vis) != 0 {
		t.Fatalf("la lista de proyectos visibles no debe incluirlos: %d", len(vis))
	}
	if blocked, _ := az.StrongAuthBlocked(ctx, authz.ActorOf(e.maint), e.org.ID); !blocked {
		t.Fatal("StrongAuthBlocked debe decir que sí")
	}
	// Un token no es un segundo factor: un token de quien no cumple tampoco abre nada.
	tok := authz.TokenScope{Permissions: map[authz.Action]bool{authz.ProjectRead: true}}
	if az.Can(ctx, authz.ActorOf(e.maint).WithToken(tok), authz.ProjectRead, authz.ProjectRes(e.proj)) {
		t.Fatal("el token de quien no cumple no abre el proyecto")
	}
	if !az.Can(ctx, authz.ActorOf(e.owner).WithToken(tok), authz.ProjectRead, authz.ProjectRes(e.proj)) {
		t.Fatal("el token de quien cumple sí")
	}
	// Con una passkey cumple, igual que con un TOTP.
	e.addPasskey(t, e.maint)
	if !read(e.maint) {
		t.Fatal("con una passkey el mantenedor abre el proyecto")
	}

	// Agentes: la política recae en su responsable persona. El agente no pasa del rol de su responsable, así que este lo tiene.
	if _, err := e.pool.Exec(ctx, `INSERT INTO project_roles (org_id, project_id, user_id, role) VALUES ($1, $2, $3, 'reader')`, e.org.ID, e.proj.ID, e.reader.ID); err != nil {
		t.Fatal(err)
	}
	bot, err := e.svc.CreateAgent(ctx, e.caller(e.reader), accounts.AgentInput{Handle: "bot-lector", Bio: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO project_roles (org_id, project_id, user_id, role) VALUES ($1, $2, $3, 'reader')`, e.org.ID, e.proj.ID, bot.ID); err != nil {
		t.Fatal(err)
	}
	if read(bot) {
		t.Fatal("el agente cuyo responsable no cumple queda fuera con él")
	}
	e.confirmTOTP(t, e.reader)
	if !read(bot) {
		t.Fatal("al cumplir su responsable, el agente vuelve")
	}
	orgBot, err := e.svc.CreateAgent(ctx, e.caller(e.maint), accounts.AgentInput{Handle: "bot-org", Org: &e.org})
	if err != nil {
		t.Fatal(err)
	}
	if blocked, _ := az.StrongAuthBlocked(ctx, authz.ActorOf(orgBot), e.org.ID); blocked {
		t.Fatal("un agente de la organización no tiene responsable persona: la política no lo bloquea")
	}

	// El informe de cumplimiento es de dueños y no expulsa a nadie.
	if _, err := e.svc.StrongAuthReport(ctx, e.caller(e.maint), e.org); accounts.KindOf(err) != accounts.KindForbidden {
		t.Fatalf("el informe es de dueños: %v", err)
	}
	if _, err := e.pool.Exec(ctx, `DELETE FROM webauthn_credentials WHERE user_id = $1`, e.maint.ID); err != nil {
		t.Fatal(err)
	}
	rep, err := e.svc.StrongAuthReport(ctx, e.caller(e.owner), e.org)
	if err != nil {
		t.Fatal(err)
	}
	missing := map[string]bool{}
	for _, m := range rep.Members {
		if !m.Complies() {
			missing[m.User.Handle] = true
		}
	}
	if !rep.Required || !missing["mante"] || !missing["admin"] || missing["dueno"] || missing["lector"] || rep.Missing != 2 || !rep.CallerOK {
		t.Fatalf("informe inesperado: %+v (faltan %v)", rep, missing)
	}

	// Un dueño que dejó de cumplir sigue pudiendo apagarla (no queda atrapado) y se audita.
	if _, err := e.pool.Exec(ctx, `DELETE FROM user_totp WHERE user_id = $1`, e.owner.ID); err != nil {
		t.Fatal(err)
	}
	if read(e.owner) {
		t.Fatal("el dueño sin factor queda fuera de los proyectos")
	}
	if err := e.svc.SetStrongAuth(ctx, e.caller(e.owner), e.org, false); err != nil {
		t.Fatalf("un dueño sin factor debe poder apagar la política: %v", err)
	}
	if !read(e.owner) {
		t.Fatal("apagada, vuelve a leer")
	}
	got := e.auditActions(t)
	var on, off bool
	for _, a := range got {
		on, off = on || a == audit.OrgStrongAuthOn+":ok", off || a == audit.OrgStrongAuthOff+":ok"
	}
	if !on || !off {
		t.Fatalf("auditoría de la política: %v", got)
	}
}
