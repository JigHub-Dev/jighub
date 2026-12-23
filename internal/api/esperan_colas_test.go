package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

// Las colas salen en `awaiting-reply` solo a quien puede resolverlas: un agente no ve reportes ni textos retenidos.
func TestAPIEsperanColas(t *testing.T) {
	f := withAccounts(t)
	ctx := context.Background()
	com := community.New(f.pool, f.q)
	access := func(_ context.Context, u store.User, _ store.Project) (bool, bool) {
		return u.ID == f.ana.ID, u.ID == f.ana.ID
	}
	com.SetAccess(access)
	f.a.SetCommunity(api.CommunityTools{Com: com, Access: access, Pool: f.pool})
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	nueva, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "nueva", DisplayName: "Nueva"})
	if err != nil {
		t.Fatal(err)
	}
	f.exec(t, `INSERT INTO reports (target_kind, target_id, target_label, project_id, reason, created_at)
		VALUES ('project', $1, 'abierto', $2, 'spam', now() - interval '10 days')`, f.pub.ID.String(), f.pub.ID)
	f.exec(t, `INSERT INTO held_contributions (project_id, author_id, kind, title, body, created_at)
		VALUES ($1, $2, 'issue', 'zzretenido', 'texto', now() - interval '10 days')`, f.pub.ID, nueva.ID)

	path := strings.TrimSuffix(wikiPub, "/wiki") + "/awaiting-reply"
	reasons := func(data any) map[string]bool {
		out := map[string]bool{}
		list, _ := data.([]any)
		for _, x := range list {
			item, _ := x.(map[string]any)
			reason, _ := item["reason"].(string)
			out[reason] = true
		}
		return out
	}
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings)
	code, obj, _ := f.send("GET", path, ana, "")
	if code != 200 || !reasons(obj["data"])["report"] || !reasons(obj["data"])["held"] {
		t.Fatalf("la persona que mantiene: %d %v", code, obj)
	}
	code, obj, _ = f.send("GET", path+"?days=30", ana, "")
	if code != 200 || len(reasons(obj["data"])) != 0 {
		t.Fatalf("todavía no llevan 30 días: %d %v", code, obj)
	}
	// El agente, con o sin permiso para la lista, nunca ve lo que es de personas.
	agent := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectSettings)
	code, obj, _ = f.send("GET", path, agent, "")
	if code != 200 && code != 403 {
		t.Fatalf("agente: %d %v", code, obj)
	}
	if got := reasons(obj["data"]); got["report"] || got["held"] || got["appeal"] {
		t.Errorf("el agente ve lo de personas: %v", obj)
	}
}
