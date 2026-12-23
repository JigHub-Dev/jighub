package accounts_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/audit"
	"jighub/internal/authz"
)

// Quitar a alguien de un equipo o de la organización deja la línea en su registro, y solo en el suyo.
func TestQuitarDejaLineaSoloASuCuenta(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	team, _ := joinTeam(t, e, "nucleo", authz.RoleReader)
	if err := e.svc.AddTeamMember(ctx, e.caller(e.owner), e.org, team.ID, e.reader.Handle); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RemoveTeamMember(ctx, e.caller(e.owner), e.org, team.ID, e.reader.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RemoveMember(ctx, e.caller(e.owner), e.org, e.reader.ID); err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for _, r := range e.securityLog(t, e.reader) {
		seen[r.Action] = string(r.Detail)
	}
	for _, want := range []string{audit.TeamLeft, audit.OrgRemoved} {
		if !strings.Contains(seen[want], e.org.Slug) {
			t.Errorf("falta %s en su registro: %q", want, seen[want])
		}
	}
	for _, r := range e.securityLog(t, e.maint) {
		if r.Action == audit.TeamLeft || r.Action == audit.OrgRemoved {
			t.Errorf("otra cuenta ve la línea ajena: %s", r.Action)
		}
	}
}
