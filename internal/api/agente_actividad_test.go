package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/bitacora"
	"jighub/internal/store"
)

// La actividad de un agente: quien responde por él ve lo que todavía puede leer, la dueña de una organización solo lo de la
// suya y otra cuenta no ve nada, ni que el agente existe.
func TestActividadDeUnAgente(t *testing.T) {
	m := withAccounts(t)
	ctx := context.Background()
	m.h = api.New(api.Deps{Q: m.q, Authz: authz.New(m.q), Tokens: m.tok, BaseURL: "https://hub.example.com", Accounts: m.acc,
		Activity: bitacora.New(m.pool, authz.New(m.q))})
	other, err := m.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	far, err := m.q.CreateProject(ctx, store.CreateProjectParams{OrgID: other.ID, Slug: "lejos", Name: "Lejos", JigdProject: "lejos", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: m.org.ID, ProjectID: m.priv.ID, UserID: &m.bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := m.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []store.Project{m.pub, m.priv, far} {
		exec(`INSERT INTO issues (project_id, number, title, author_kind, author_id, author_name) VALUES ($1, 1, $2, 'agent', $3, $4)`,
			p.ID, "qx-issue-"+p.Slug, m.bot.ID, m.bot.Handle)
		exec(`INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_id, author_name, body)
			VALUES ($1, 'issue', '1', 'agent', $2, $3, 'hecho')`, p.ID, m.bot.ID, m.bot.Handle)
	}
	for _, x := range []struct {
		org      any
		kind, id string
		action   string
	}{
		{m.org.ID, "project", "cerrado", "proposal.verdict"},
		{other.ID, "project", "lejos", "proposal.automerge_on"},
		{nil, "token", "x", "token.rotated"},
		// De acme y sin proyecto que se pueda saber: puede ser de uno privado.
		{m.org.ID, "issue", "x", "comment.delete"},
	} {
		exec(`INSERT INTO audit_events (org_id, actor_id, actor_kind, action, resource_kind, resource_id) VALUES ($1, $2, 'agent', $3, $4, $5)`,
			x.org, m.bot.ID, x.action, x.kind, x.id)
	}

	ana := m.token(t, m.ana, m.ana, authz.ProjectRead, authz.AccountSessions)
	plain := m.token(t, m.ana, m.ana, authz.ProjectRead)
	olga := m.token(t, m.olga, m.olga, authz.ProjectRead, authz.OrgAudit)
	beto := m.token(t, m.beto, m.beto, authz.ProjectRead, authz.AccountSessions)
	self := m.token(t, m.bot, m.ana, authz.ProjectRead)
	path := "/api/v1/agents/" + m.bot.Handle + "/activity"

	read := func(url, token string) (int, string) {
		t.Helper()
		code, obj, _ := m.send("GET", url, token, "")
		b, err := json.Marshal(obj)
		if err != nil {
			t.Fatal(err)
		}
		return code, string(b)
	}
	sees := func(url, token string, yes, no []string) {
		t.Helper()
		code, body := read(url, token)
		if code != http.StatusOK {
			t.Fatalf("%s: %d %s", url, code, body)
		}
		for _, s := range yes {
			if !strings.Contains(body, s) {
				t.Errorf("%s: falta %q en %s", url, s, body)
			}
		}
		for _, s := range no {
			if strings.Contains(body, s) {
				t.Errorf("%s: sale %q en %s", url, s, body)
			}
		}
	}

	sees(path, ana, []string{"qx-issue-abierto", "qx-issue-cerrado", "qx-issue-lejos", "proposal.verdict", "proposal.automerge_on", "token.rotated"},
		[]string{"comment.delete"}) // miembro y responsable, pero no dueña
	sees(path, self, []string{"qx-issue-abierto", "qx-issue-cerrado"}, []string{"comment.delete"})
	sees(path+"?project=acme/abierto", ana, []string{"qx-issue-abierto"}, []string{"qx-issue-cerrado", "qx-issue-lejos", "token.rotated"})
	sees(path+"?kind=comentario", ana, []string{"en un issue"}, []string{"qx-issue-abierto", "token.rotated"})
	sees(path+"?until=2000-01-01", ana, []string{`"data":[]`}, []string{"qx-"})

	// La dueña de acme ve solo lo de acme.
	sees(path+"?org=acme", olga, []string{"qx-issue-abierto", "qx-issue-cerrado", "proposal.verdict", "comment.delete"},
		[]string{"qx-issue-lejos", "otra/", "proposal.automerge_on", "token.rotated"})
	sees(path+"/summary?org=acme", olga, []string{"acme/cerrado", `"total":6`}, []string{"otra"})

	// Ni sin organización, ni en la de otros, ni sin el permiso, ni otra cuenta.
	for url, token := range map[string]string{
		path: olga, path + "?org=otra": olga, path + "/summary": beto, path + "?org=acme": beto, path + "?x=sin-permiso": plain,
	} {
		if code, body := read(url, token); code != http.StatusNotFound || strings.Contains(body, "qx-") {
			t.Errorf("%s: %d %s", url, code, body)
		}
	}
	if code, body := read(path, ""); code != http.StatusUnauthorized {
		t.Errorf("sin token: %d %s", code, body)
	}

	// Ana pierde el acceso al proyecto privado: lo de allí deja de salirle, también en el resumen.
	exec(`DELETE FROM project_roles WHERE project_id = $1 AND user_id = $2`, m.priv.ID, m.ana.ID)
	sees(path, ana, []string{"qx-issue-abierto"}, []string{"qx-issue-cerrado", "cerrado", "proposal.verdict"})
	sees(path+"/summary", ana, []string{"acme/abierto"}, []string{"cerrado"})
	if code, body := read(path+"?project=acme/cerrado", ana); code != http.StatusNotFound {
		t.Errorf("proyecto sin acceso: %d %s", code, body)
	}
}
