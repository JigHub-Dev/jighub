package api_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/automations"
	"jighub/internal/boards"
	"jighub/internal/congelacion"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// Lo que se crea en los ajustes del proyecto y de la organización devuelve su página web.
func TestLoCreadoEnAjustesDevuelveSuPagina(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.a.SetFreeze(congelacion.New(f.pool, authz.New(f.q)))
	c := conv.New(f.pool, f.q)
	l := labels.New(f.q, c)
	iss := issues.New(f.pool, f.q, c, l)
	f.a.SetAutomations(api.AutomationTools{Automations: automations.New(f.pool, f.q, authz.New(f.q), iss, l, boards.New(f.pool, f.q, iss, l), c)})
	if err := f.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: string(authz.RoleOwner)}); err != nil {
		t.Fatal(err)
	}
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectComment, authz.ProjectSettings,
		authz.OrgRead, authz.OrgFreeze, authz.OrgIssueTypes, authz.UserReplies, authz.UserRead)
	const project = "/api/v1/projects/acme/cerrado"
	f.a.SetReleases(api.ReleaseTools{})                                                                         // las rutas de hitos de organización
	freeze := `{"ends_at":"` + time.Now().Add(24*time.Hour).UTC().Format(time.RFC3339) + `","reason":"cierre"}` // como mucho 92 días
	for _, x := range []struct{ route, body, page string }{
		{project + "/freezes", freeze, "/acme/cerrado/congelacion"},
		{"/api/v1/orgs/acme/freezes", freeze, "/orgs/acme/congelacion"},
		{project + "/automations", `{"trigger":"stale","action":"notify","days":30}`, "/acme/cerrado/ajustes/automatizaciones"},
		{project + "/recurring-issues", `{"title":"Revisar","every":"week","weekdays":[1],"hour":9,"body":"lista"}`, "/acme/cerrado/ajustes/issues-repetidos"},
		{project + "/agent-notes", `{"text":"Levanta la base antes de probar"}`, "/acme/cerrado/notas-agentes"},
		{"/api/v1/orgs/acme/issue-types", `{"name":"Deuda","color":"ff0000"}`, "/orgs/acme/tipos-de-issue"},
		{"/api/v1/user/saved-replies", `{"title":"Más datos","body":"¿Qué versión usas?"}`, "/ajustes/respuestas"},
	} {
		code, o, _ := f.send("POST", x.route, tok, x.body)
		id, _ := o["id"].(string)
		url, _ := o["url"].(string)
		if code != 201 || id == "" || url != "https://hub.example.com"+x.page {
			t.Errorf("%s: %d %v", x.route, code, o)
		}
	}
	// El hito de organización da la página del hito de cada proyecto.
	code, o, _ := f.send("POST", "/api/v1/orgs/acme/milestones", tok, `{"action":"create","title":"v1","projects":["cerrado"]}`)
	done, _ := o["done"].([]any)
	if code != 200 || len(done) != 1 {
		t.Fatalf("hito: %d %v", code, o)
	}
	first, _ := done[0].(map[string]any)
	if url, _ := first["url"].(string); !strings.HasPrefix(url, "https://hub.example.com/acme/cerrado/hitos/") {
		t.Fatalf("url del hito: %v", first)
	}
}
