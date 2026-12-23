package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Las contribuciones de una organización: la dueña ve lo que hicieron sus miembros y sus agentes dentro, por proyecto; no sale
// nadie de fuera ni nada de otra organización, y quien no lee la auditoría no lo ve.
func TestContribucionesDeUnaOrganizacion(t *testing.T) {
	m := withAccounts(t)
	ctx := context.Background()
	other, err := m.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra", Private: true})
	if err != nil {
		t.Fatal(err)
	}
	far, err := m.q.CreateProject(ctx, store.CreateProjectParams{OrgID: other.ID, Slug: "lejos", Name: "Lejos", JigdProject: "lejos", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	carla, err := m.q.CreateUser(ctx, store.CreateUserParams{Handle: "carla", DisplayName: "Carla"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: other.ID, UserID: carla.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	// Un agente de un miembro que aquí no hizo nada: no se enseña.
	if _, err := m.acc.CreateAgent(ctx, m.caller(m.beto), accounts.AgentInput{Handle: "quieto-beto"}); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := m.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	issue := func(p store.Project, n int, by store.User) {
		exec(`INSERT INTO issues (project_id, number, title, author_kind, author_id, author_name) VALUES ($1, $2, 'qx', 'user', $3, $4)`,
			p.ID, n, by.ID, by.Handle)
		exec(`INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_id, author_name, body)
			VALUES ($1, 'issue', $2, 'user', $3, $4, 'hecho')`, p.ID, "1", by.ID, by.Handle)
	}
	issue(m.pub, 1, m.ana)
	issue(m.pub, 2, m.out) // alguien de fuera, dentro de la organización
	issue(far, 1, m.ana)   // un miembro, fuera de la organización
	exec(`UPDATE issues SET state = 'closed', close_reason = 'resolved', closed_at = now(), closed_by = 'beto' WHERE project_id = $1 AND number = 1`, m.pub.ID)
	exec(`INSERT INTO trunk_index (project_id, tx, parent, kind, agent, motive, task, folder, files, has_notes, landed_at)
		VALUES ($1, 1, 0, 'land', 'beto', 'm', 't', 'f', 1, false, now())`, m.pub.ID)
	exec(`INSERT INTO change_authorship (project_id, tx, author_id, source) VALUES ($1, 1, $2, 'jighub')`, m.pub.ID, m.beto.ID)
	for _, p := range []store.Project{m.priv, far} {
		exec(`INSERT INTO agent_token_usage (project_id, account_id, key, day, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens)
			VALUES ($1, $2, 'k', (now() AT TIME ZONE 'UTC')::date, 'm', 100, 50, 0, 0)`, p.ID, m.bot.ID)
	}

	const path = "/api/v1/orgs/acme/contributions"
	owner := m.token(t, m.olga, m.olga, authz.OrgRead, authz.ProjectRead, authz.OrgAudit)
	code, body, _, _ := m.get(path+"?days=30", owner)
	if code != http.StatusOK {
		t.Fatalf("dueña: %d %v", code, body)
	}
	filas := map[string]map[string]any{}
	for _, v := range body["accounts"].([]any) {
		x := v.(map[string]any)
		filas[x["account"].(string)] = x["totals"].(map[string]any)
	}
	for _, c := range []struct {
		account, field string
		want           float64
	}{
		{"ana", "issues_opened", 1}, {"ana", "comments", 1}, {"ana", "changes", 0},
		{"beto", "changes", 1}, {"beto", "issues_closed", 1},
		{"claude-ana", "tokens", 150}, {"olga", "comments", 0}, {"mara", "changes", 0},
	} {
		if filas[c.account] == nil || filas[c.account][c.field] != c.want {
			t.Errorf("%s %s: %v, se esperaba %v", c.account, c.field, filas[c.account], c.want)
		}
	}
	for _, out := range []string{"fuera", "carla", "quieto-beto"} {
		if filas[out] != nil {
			t.Errorf("sale %q: %v", out, filas[out])
		}
	}
	totals := body["totals"].(map[string]any)
	if totals["issues_opened"] != 1.0 || totals["comments"] != 1.0 || totals["tokens"] != 150.0 {
		t.Errorf("totales: %v", totals)
	}

	req := httptest.NewRequest("GET", path+"?format=csv&project=cerrado", nil)
	req.Header.Set("Authorization", "Bearer "+owner)
	w := httptest.NewRecorder()
	m.h.ServeHTTP(w, req)
	csv := w.Body.String()
	if w.Code != http.StatusOK || !strings.HasPrefix(csv, "account,kind,responsible,project,changes") ||
		!strings.Contains(csv, "claude-ana,agent,ana,acme/cerrado,0,0,0,0,0,0,0,0,0,150\n") {
		t.Errorf("csv: %d %s", w.Code, csv)
	}
	if strings.Contains(csv, "lejos") || strings.Contains(csv, "acme/abierto") || strings.Contains(csv, "fuera") {
		t.Errorf("el CSV de un proyecto trae de más: %s", csv)
	}
	if code, _, _, _ := m.get(path+"?project=lejos", owner); code != http.StatusNotFound {
		t.Errorf("proyecto de otra organización: %d", code)
	}

	for quien, c := range map[string]struct {
		token string
		want  []int
	}{
		"sin marcar el permiso":         {m.token(t, m.olga, m.olga, authz.OrgRead, authz.ProjectRead), []int{403}},
		"un miembro que no es dueño":    {m.token(t, m.ana, m.ana, authz.OrgRead, authz.OrgAudit), []int{403}},
		"alguien de fuera":              {m.token(t, m.out, m.out, authz.OrgRead, authz.OrgAudit), []int{403, 404}},
		"la dueña de otra organización": {m.token(t, carla, carla, authz.OrgRead, authz.OrgAudit), []int{403, 404}},
	} {
		code, body, _, _ := m.get(path, c.token)
		if code != c.want[0] && code != c.want[len(c.want)-1] {
			t.Errorf("%s: %d %v", quien, code, body)
		}
		if body["accounts"] != nil {
			t.Errorf("%s ve el informe", quien)
		}
	}
}
