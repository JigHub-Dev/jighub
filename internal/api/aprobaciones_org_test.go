package api_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// El cambio de un agente de una organización lo deciden sus dueños y los mantenedores del proyecto; el de un agente de una persona,
// nunca esa persona. Ser miembro no basta, y un agente no decide.
func TestAprobarCambiosDeAgentesDeUnaOrganizacion(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO users (handle, display_name, kind, responsible_org_id) VALUES ('bot-org', 'Bot', 'agent', $1)`,
		`INSERT INTO users (handle, display_name, kind, responsible_org_id) VALUES ('bot-org-2', 'Bot 2', 'agent', $1)`,
	} {
		if _, err := f.pool.Exec(ctx, q, f.org.ID); err != nil {
			t.Fatal(err)
		}
	}
	agent := map[string]string{"A1": "bot-org", "A2": "bot-org/sub", "A3": "claude-ana", "A4": "bot-org-2"}
	state := map[string]string{"A1": "pending", "A2": "pending", "A3": "pending", "A4": "pending"}
	f.a.SetTools(api.Tools{JD: fakeJigd(t, func(op string, args map[string]any) (any, string) {
		id, _ := args["id"].(string)
		if state[id] == "" {
			return nil, "NotFound"
		}
		if op == "approve" {
			state[id] = "landed"
		}
		return map[string]any{"id": id, "state": state[id], "agent": agent[id], "created_unix_ms": time.Now().UnixMilli()}, ""
	})})
	// Ana: mantenedora del proyecto (y responsable de claude-ana). Beto: solo contribuidor. Olga: dueña de la organización.
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	olga, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "olga", DisplayName: "Olga"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: olga.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	perms := []authz.Action{authz.ProjectRead, authz.ProjectApprove}
	ana := f.token(t, f.ana, f.ana, perms...)
	beto := f.token(t, f.beto, f.beto, perms...)
	duena := f.token(t, olga, olga, perms...)
	base := "/api/v1/projects/acme/abierto/approvals/"
	check := func(who, token, path string, want int, code string) {
		t.Helper()
		got, obj, _ := f.send("POST", base+path, token, "")
		if got != want || code != "" && errCode(obj) != code {
			t.Errorf("%s %s: %d %v (quiero %d %s)", who, path, got, obj, want, code)
		}
	}
	check("miembro sin mantener", beto, "A1/approve", 403, "forbidden")
	check("responsable persona", ana, "A3/approve", 403, "own_change")
	check("mantenedora", ana, "A1/approve", 200, "")
	check("dueña de la organización, subagente", duena, "A2/approve", 200, "")
	check("dueña, agente de una persona ajena", duena, "A3/approve", 200, "")
	bot := f.token(t, f.bot, f.ana, perms...)
	check("agente", bot, "A4/approve", 403, "forbidden")

	var calidad, responsable string
	if err := f.pool.QueryRow(ctx, `SELECT detail->>'calidad', detail->>'responsable' FROM audit_events WHERE action = 'approval.approve' AND actor_id = $1 AND detail->>'agente' = 'bot-org/sub'`, olga.ID).
		Scan(&calidad, &responsable); err != nil {
		t.Fatal(err)
	}
	if calidad != "dueño de la organización responsable del agente" || responsable != "org:"+f.org.ID.String() {
		t.Errorf("auditoría: %q %q", calidad, responsable)
	}
}
