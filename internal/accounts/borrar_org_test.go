package accounts_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/rls"
)

// Corre además todas las consultas del borrado: un nombre de columna mal puesto sale aquí.
func TestBorrarUnaOrganizacion(t *testing.T) {
	e := newEnv(t)
	ctx := rls.Maintenance(context.Background(), "prueba")
	sql := func(q string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	left := func() string {
		t.Helper()
		out, err := e.svc.OrgDeletionPreview(ctx, e.caller(e.owner), e.org)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(out, " ")
	}

	wantKind(t, e.svc.DeleteOrg(ctx, e.caller(e.maint), e.org, e.org.Slug), accounts.KindForbidden, "quien mantiene")
	wantKind(t, e.svc.DeleteOrg(ctx, e.conToken(e.owner, authz.OrgSettings), e.org, e.org.Slug), accounts.KindForbidden, "con un token")
	wantKind(t, e.svc.DeleteOrg(ctx, e.caller(e.owner), e.org, "otra"), accounts.KindInvalid, "nombre mal escrito")
	if got := left(); !strings.Contains(got, "proyectos") {
		t.Errorf("con proyectos: %q", got)
	}
	wantKind(t, e.svc.DeleteOrg(ctx, e.caller(e.owner), e.org, e.org.Slug), accounts.KindConflict, "con proyectos")

	sql("DELETE FROM projects WHERE org_id = $1", e.org.ID)
	if _, err := e.svc.CreateTeam(ctx, e.caller(e.owner), e.org, "core", "Core", ""); err != nil {
		t.Fatal(err)
	}
	bot := e.agenteDe(t, "bot-de-la-org", e.owner)
	sql("UPDATE users SET responsible_org_id = $1, responsible_user_id = NULL WHERE id = $2", e.org.ID, bot.ID)
	if got := left(); !strings.Contains(got, "agentes") {
		t.Errorf("con un agente activo: %q", got)
	}
	sql("UPDATE users SET disabled_at = now() WHERE id = $1", bot.ID)
	if got := left(); got != "" {
		t.Fatalf("vacía y aún no se puede: %q", got)
	}

	if err := e.svc.DeleteOrg(ctx, e.caller(e.owner), e.org, e.org.Slug); err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.GetOrg(ctx, e.org.ID); err == nil {
		t.Error("la organización sigue")
	}
	var n int
	if err := e.pool.QueryRow(ctx, "SELECT count(*) FROM renamed_names WHERE kind = 'org' AND slug = $1", e.org.Slug).Scan(&n); err != nil || n != 1 {
		t.Errorf("el nombre no quedó reservado: %d %v", n, err)
	}
	if u, err := e.q.GetUser(ctx, bot.ID); err != nil || u.ResponsibleUserID == nil || *u.ResponsibleUserID != e.owner.ID || !u.DisabledAt.Valid {
		t.Errorf("el agente de la organización: %+v %v", u, err)
	}
	if !contains(e.auditActions(t), "org.deleted:ok") {
		t.Error("no quedó en la auditoría")
	}
}
