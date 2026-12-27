package api_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/dbtest"
	"jighub/internal/recuerdo"
	"jighub/internal/store"
	"jighub/internal/tapado"
)

// Los avisos y «lo mío desde el cursor» contestan, con las lecturas juntas como en el servidor, lo mismo que pidiéndolas de
// una en una y con los mismos permisos, sin consultas por fila ni por proyecto y en pocas idas a la base.
func TestAPIAvisosPocasIdas(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	projects := []store.Project{f.pub, f.priv}
	for i := range 6 {
		p, err := f.q.CreateProject(ctx, store.CreateProjectParams{OrgID: f.org.ID, Slug: fmt.Sprintf("p%d", i), Name: "P", JigdProject: fmt.Sprintf("p%d", i), Visibility: "private"})
		if err != nil {
			t.Fatal(err)
		}
		if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: p.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
			t.Fatal(err)
		}
		projects = append(projects, p)
	}
	for i := range 20 { // los dos últimos proyectos solo salen en las menciones
		p := projects[i%6]
		exec(`INSERT INTO notifications (user_id, project_id, kind, urgency, subject, title, href, updated_at, saved_at)
			VALUES ($1, $2, 'ci_failed', 'resumen', $3, $3, '/acme/x', now() - interval '1 hour' - $4 * interval '1 second', CASE WHEN $4 < 3 THEN now() END)`,
			f.ana.ID, p.ID, fmt.Sprintf("s%d", i), i)
	}
	for i, p := range projects {
		exec(`INSERT INTO conv_notices (recipient_user_id, project_id, kind, subject_kind, subject_key, from_name, excerpt, created_at)
			VALUES ($1, $2, 'mention', 'land', '1', 'ana', 'x', now() - interval '2 hours' - $3 * interval '1 second')`, f.ana.ID, p.ID, i)
	}
	token := f.token(t, f.ana, f.ana, authz.UserRead, authz.UserNotifications)
	tools := api.Tools{MentionText: func(n store.ListNoticesForUserRow) (string, string) {
		return n.FromName + " te mencionó", "/" + n.OrgSlug + "/" + n.ProjectSlug
	}}
	get := func(h http.Handler, path string) (int, string) {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}

	f.a.SetTools(tools) // el manejador de referencia: de una en una
	check := func(name string, joined bool) map[string]int {
		t.Helper()
		pool, seen := dbtest.Contado(t, f.pool)
		base := store.New(db.Joined{Pool: pool})
		a := api.New(api.Deps{Q: tapado.Lecturas(base), Authz: authz.New(recuerdo.Queries{Queries: base}), Tokens: f.tok,
			BaseURL: "https://hub.example.com", DB: pool, SecretKey: testSecretKey})
		a.SetTools(tools)
		remembering := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { a.ServeHTTP(w, r.WithContext(db.Remember(r.Context()))) })
		sizes := map[string]int{}
		for _, path := range []string{"/api/v1/user/notifications", "/api/v1/user/notifications?saved=true", "/api/v1/user/notifications?done=true", "/api/v1/user/events"} {
			code, want := get(f.h, path)
			get(remembering, path) // lo que la primera petición de una ficha escribe no cuenta
			seen.Tomar("")
			gotCode, got := get(remembering, path)
			trips := seen.Idas()
			queries := seen.Tomar("")
			if gotCode != code || got != want || code != http.StatusOK {
				t.Errorf("%s %s: juntas contesta otra cosa: %d %s\nen vez de %d %s", name, path, gotCode, got, code, want)
			}
			sizes[path] = strings.Count(got, `"id":`)
			t.Logf("%s %s: %d consultas, %d idas, %d avisos", name, path, len(queries), trips, sizes[path])
			if !joined {
				continue
			}
			times := map[string]int{}
			for _, q := range queries {
				head, _, _ := strings.Cut(q, "\n")
				if times[head]++; times[head] == 2 {
					t.Errorf("%s %s: repetida: %s", name, path, head)
				}
			}
			if trips > 8 {
				t.Errorf("%s %s: %d idas para %d consultas: %q", name, path, trips, len(queries), queries)
			}
		}
		return sizes
	}

	all := check("todo", true)
	// El tope de días de un proyecto y la verificación en dos pasos de la organización esconden lo mismo por los dos caminos.
	exec(`INSERT INTO project_rules (project_id, max_token_days, tokens_since) VALUES ($1, 1, NULL)`, f.priv.ID)
	capped := check("con tope de días", true)
	if capped["/api/v1/user/events"] >= all["/api/v1/user/events"] {
		t.Errorf("el tope de días no esconde nada: %d de %d", capped["/api/v1/user/events"], all["/api/v1/user/events"])
	}
	if err := f.q.SetOrgStrongAuth(ctx, store.SetOrgStrongAuthParams{ID: f.org.ID, RequireStrongAuth: true}); err != nil {
		t.Fatal(err)
	}
	if shut := check("sin segundo factor", false); shut["/api/v1/user/events"] != 0 || shut["/api/v1/user/notifications"] != 0 {
		t.Errorf("sin el segundo factor que pide la organización salen avisos suyos: %v", shut)
	}
}
