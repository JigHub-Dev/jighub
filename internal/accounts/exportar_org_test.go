package accounts_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Corre además todas las consultas de la exportación: un nombre de columna mal puesto sale aquí.
func TestExportarUnaOrganizacion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, "UPDATE users SET email = handle || '@secreto.example'"); err != nil {
		t.Fatal(err)
	}
	team, err := e.svc.CreateTeam(ctx, e.caller(e.maint), e.org, "core", "Core", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddTeamMember(ctx, e.caller(e.maint), e.org, team.ID, "lector"); err != nil {
		t.Fatal(err)
	}

	if err := e.svc.SetOrgDuty(ctx, e.caller(e.owner), e.org, "lector", authz.DutyBilling, true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO takedowns (organization_id, author_id, kind, ref, reason, by_id, appeal, appealed_at, appealed_by)
		VALUES ($1, $2, 'org-page', 'x', 'derechos', $3, 'Es nuestro.', now(), $2)`, e.org.ID, e.maint.ID, e.owner.ID); err != nil {
		t.Fatal(err)
	}

	data, err := e.svc.ExportOrg(ctx, e.caller(e.owner), e.org, "https://jighub.example/")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range accounts.OrgExportSections {
		if _, ok := data[k]; !ok {
			t.Errorf("falta la sección %s", k)
		}
	}
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"lector"`, `"core"`, `"web"`, `"billing"`, "https://jighub.example/acme", "Es nuestro."} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("falta %s en %s", want, raw)
		}
	}
	if strings.Contains(string(raw), "@secreto.example") {
		t.Errorf("salió un correo: %s", raw)
	}
	if !contains(e.auditActions(t), "org.exported:ok") {
		t.Error("la descarga no quedó en la auditoría")
	}

	if strings.Contains(string(raw), `"forma":"carga"`) {
		t.Error("un equipo sin reparto no lo lleva")
	}
	if _, err := e.pool.Exec(ctx, "UPDATE teams SET review_method = 'carga', review_count = 2 WHERE org_id = $1", e.org.ID); err != nil {
		t.Fatal(err)
	}

	only, err := e.svc.ExportOrg(ctx, e.caller(e.owner), e.org, "", "equipos")
	if err != nil {
		t.Fatal(err)
	}
	if teams, err := json.Marshal(only["equipos"]); err != nil || !strings.Contains(string(teams), `"forma":"carga"`) {
		t.Errorf("falta el reparto de revisiones: %s %v", teams, err)
	}
	if _, ok := only["miembros"]; ok {
		t.Error("se pidió solo equipos")
	}
	_, err = e.svc.ExportOrg(ctx, e.caller(e.owner), e.org, "", "correos")
	wantKind(t, err, accounts.KindInvalid, "sección inventada")

	_, err = e.svc.ExportOrg(ctx, e.caller(e.maint), e.org, "")
	wantKind(t, err, accounts.KindForbidden, "quien mantiene")
	_, err = e.svc.ExportOrg(ctx, e.conToken(e.owner, authz.OrgSettings), e.org, "")
	wantKind(t, err, accounts.KindForbidden, "token sin marcar")
	if _, err := e.svc.ExportOrg(ctx, e.conToken(e.owner, authz.OrgExport), e.org, ""); err != nil {
		t.Errorf("token marcado de la dueña: %v", err)
	}
	for handle, de := range map[string]struct {
		u   store.User
		may bool
	}{"bot-de-duena": {e.owner, true}, "bot-de-mantenedor": {e.maint, false}} {
		bot := e.agenteDe(t, handle, de.u)
		if err := e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: bot.ID, Role: "contributor"}); err != nil {
			t.Fatal(err)
		}
		_, err := e.svc.ExportOrg(ctx, e.conToken(bot, authz.OrgExport), e.org, "")
		if de.may && err != nil {
			t.Errorf("%s: %v", handle, err)
		}
		if !de.may {
			wantKind(t, err, accounts.KindForbidden, handle)
		}
	}
}
