package accounts_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func (e *env) securityLog(t *testing.T, who store.User) []store.ListAccountLogRow {
	t.Helper()
	rows, err := e.svc.SecurityLog(context.Background(), e.caller(who), accounts.SecurityLogFilter{}, 0, 200)
	if err != nil {
		t.Fatalf("SecurityLog: %v", err)
	}
	return rows
}

func hasIP(rows []store.ListAccountLogRow, ip string) bool {
	for _, r := range rows {
		if r.Ip == ip {
			return true
		}
	}
	return false
}

func TestRegistroDeSeguridadAislaCuentas(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	write := func(ev audit.Event) {
		t.Helper()
		if err := audit.Write(ctx, e.q, ev); err != nil {
			t.Fatal(err)
		}
	}
	write(audit.Event{ActorID: e.owner.ID, Action: audit.LoginPasskey, ResourceKind: "user", ResourceID: e.owner.Handle, IP: "198.51.100.1"})
	write(audit.Event{ActorID: e.maint.ID, Action: audit.LoginPasskey, ResourceKind: "user", ResourceID: e.maint.Handle, IP: "198.51.100.2"})
	// Lo que la dueña hace sobre la cuenta de otra persona es de esa persona, no suyo.
	write(audit.Event{OrgID: &e.org.ID, ActorID: e.owner.ID, Action: audit.MemberRole, ResourceKind: "user", ResourceID: e.maint.Handle, IP: "198.51.100.3"})

	own := e.securityLog(t, e.owner)
	if !hasIP(own, "198.51.100.1") || hasIP(own, "198.51.100.2") || hasIP(own, "198.51.100.3") {
		t.Errorf("el registro de la dueña mezcla cuentas: %+v", own)
	}
	for _, r := range own {
		if r.ResourceKind == "user" && r.ResourceID != e.owner.Handle && r.ResourceID != e.owner.ID.String() {
			t.Errorf("línea sobre otra cuenta: %s %s", r.Action, r.ResourceID)
		}
	}
	other := e.securityLog(t, e.maint)
	if !hasIP(other, "198.51.100.2") || !hasIP(other, "198.51.100.3") || hasIP(other, "198.51.100.1") {
		t.Errorf("registro de la otra cuenta: %+v", other)
	}

	// El corte de todos los accesos desde el servidor es de cada cuenta que ya existía.
	write(audit.Event{Action: audit.AccessClosed, ResourceKind: "instance", IP: "198.51.100.4"})
	if !hasIP(e.securityLog(t, e.owner), "198.51.100.4") || !hasIP(e.securityLog(t, e.maint), "198.51.100.4") {
		t.Error("el corte de todos los accesos no sale en el registro de cada cuenta")
	}

	// El filtro por tipo.
	rows, err := e.svc.SecurityLog(ctx, e.caller(e.maint), accounts.SecurityLogFilter{Kind: "entradas"}, 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	if !hasIP(rows, "198.51.100.2") || hasIP(rows, "198.51.100.3") {
		t.Errorf("filtro «entradas»: %+v", rows)
	}
}

func TestRegistroDeSeguridadPideSesionPropia(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	// La de SSO recortada a su organización (la nube, o quien administra): no.
	sso := authz.WithSSOSession(ctx, authz.SSOSession{UserID: e.owner.ID, OrgID: e.org.ID, Open: true, Narrow: true})
	_, err := e.svc.SecurityLog(sso, e.caller(e.owner), accounts.SecurityLogFilter{}, 0, 10)
	wantKind(t, err, accounts.KindForbidden, "sesión de SSO")
	_, err = e.svc.OpenSecurityLogExport(sso, e.caller(e.owner), accounts.SecurityLogFilter{})
	wantKind(t, err, accounts.KindForbidden, "descarga con sesión de SSO")

	// La que abre la cuenta entera (instalación de una sola empresa): sí.
	whole := authz.WithSSOSession(ctx, authz.SSOSession{UserID: e.owner.ID, OrgID: e.org.ID, Open: true})
	if _, err := e.svc.SecurityLog(whole, e.caller(e.owner), accounts.SecurityLogFilter{}, 0, 10); err != nil {
		t.Errorf("sesión de SSO de la cuenta entera: %v", err)
	}

	withToken := e.caller(e.owner)
	withToken.Actor = withToken.Actor.WithToken(authz.TokenScope{})
	_, err = e.svc.SecurityLog(ctx, withToken, accounts.SecurityLogFilter{}, 0, 10)
	wantKind(t, err, accounts.KindForbidden, "token")

	agent := e.caller(e.owner)
	agent.Actor.Kind = "agent"
	_, err = e.svc.SecurityLog(ctx, agent, accounts.SecurityLogFilter{}, 0, 10)
	wantKind(t, err, accounts.KindForbidden, "agente")
}
