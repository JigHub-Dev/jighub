package issueimport_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"jighub/internal/issueimport"
)

// GitHub: se piden los sub-issues y los bloqueos solo de los que dicen tenerlos; lo de otro repositorio no entra, y
// volver a importar no duplica.
func TestGitHubRelations(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	t0 := time.Date(2024, 3, 1, 10, 0, 0, 0, time.UTC)
	i1 := ghIssue(1, "open", "", "padre", 0, t0, t0)
	i1["sub_issues_summary"] = map[string]any{"total": 2}
	i2 := ghIssue(2, "open", "", "hija", 0, t0.Add(time.Hour), t0.Add(time.Hour))
	i2["issue_dependencies_summary"] = map[string]any{"total_blocked_by": 2}
	i3 := ghIssue(3, "open", "", "bloquea", 0, t0.Add(2*time.Hour), t0.Add(2*time.Hour))
	e.fake.issues = []map[string]any{i1, i2, i3}
	var asked []string
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mine := `"repository_url":"https://api.github.com/repos/Acme/App"`
		switch r.URL.Path {
		case "/repos/acme/app/issues/1/sub_issues":
			asked = append(asked, r.URL.Path)
			_, _ = w.Write([]byte(`[{"number":2,` + mine + `},{"number":9,"repository_url":"https://api.github.com/repos/acme/otra"}]`))
		case "/repos/acme/app/issues/2/dependencies/blocked_by":
			asked = append(asked, r.URL.Path)
			_, _ = w.Write([]byte(`[{"number":3,` + mine + `},{"number":40,` + mine + `}]`))
		default:
			if strings.Contains(r.URL.Path, "/sub_issues") || strings.Contains(r.URL.Path, "/dependencies/") {
				asked = append(asked, r.URL.Path)
			}
			e.fake.handle(w, r)
		}
	}))
	defer front.Close()
	e.fake.srv.URL, e.mgr.GitHubBase = front.URL, front.URL // la cabecera Link tiene que volver aquí
	r := e.run(t, issueimport.StartInput{})
	if r.Status != issueimport.Done || r.Created != 3 || r.Relations != 2 {
		t.Fatalf("resumen = %+v", r)
	}
	if len(asked) != 2 {
		t.Fatalf("se preguntó por %v", asked)
	}
	rel, err := e.svc.Relations(ctx, e.cp, 2)
	if err != nil {
		t.Fatal(err)
	}
	if rel.Parent == nil || rel.Parent.Number != 1 || len(rel.BlockedBy) != 1 || rel.BlockedBy[0].Number != 3 {
		t.Fatalf("relaciones = %+v", rel)
	}
	all := strings.Join(r.Omitted, "\n")
	if !strings.Contains(all, "1 relaciones con issues de otros repositorios") || !strings.Contains(all, "1 relaciones con issues que no están") {
		t.Fatalf("fuera = %q", all)
	}
	again := e.run(t, issueimport.StartInput{})
	if again.Unchanged != 3 || again.Relations != 0 || len(asked) != 2 {
		t.Fatalf("repetir = %+v, preguntas %v", again, asked)
	}
}

// Gitea y GitLab: las dependencias; en GitLab, dichas desde los dos lados, entran una vez.
func TestGitLabAndGiteaRelations(t *testing.T) {
	ctx := context.Background()
	t.Run("gitlab", func(t *testing.T) {
		e := setup(t)
		f := newFakeGL(t)
		t0 := time.Date(2024, 3, 1, 10, 0, 0, 0, time.UTC)
		a := glIssue(1, "opened", "a", 0, t0, t0)
		b := glIssue(2, "opened", "b", 0, t0.Add(time.Hour), t0.Add(time.Hour))
		a["project_id"], b["project_id"] = 5, 5
		f.issues = []map[string]any{a, b}
		front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case strings.HasSuffix(r.URL.Path, "/issues/1/links"):
				_, _ = w.Write([]byte(`[{"iid":2,"project_id":5,"link_type":"blocks"},{"iid":2,"project_id":5,"link_type":"relates_to"}]`))
			case strings.HasSuffix(r.URL.Path, "/issues/2/links"):
				_, _ = w.Write([]byte(`[{"iid":1,"project_id":5,"link_type":"is_blocked_by"},{"iid":1,"project_id":6,"link_type":"blocks"}]`))
			default:
				f.handle(w, r)
			}
		}))
		defer front.Close()
		f.srv.URL = front.URL
		r := e.runGL(t, f, issueimport.StartInput{Token: "glpat-prueba"})
		if r.Status != issueimport.Done || r.Relations != 1 {
			t.Fatalf("resumen = %+v", r)
		}
		rel, err := e.svc.Relations(ctx, e.cp, 2)
		if err != nil || len(rel.BlockedBy) != 1 || rel.BlockedBy[0].Number != 1 {
			t.Fatalf("relaciones = %+v, %v", rel, err)
		}
	})
	t.Run("gitea", func(t *testing.T) {
		e := setup(t)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			item := func(n, day string) string {
				return `{"number":` + n + `,"title":"T` + n + `","state":"open","comments":0,"created_at":"2026-01-0` + day + `T10:00:00Z","updated_at":"2026-01-0` + day + `T10:00:00Z"}`
			}
			switch r.URL.Path {
			case "/repos/acme/app":
				_, _ = w.Write([]byte(`{"has_issues":true}`))
			case "/repos/acme/app/issues":
				w.Header().Set("X-Total-Count", "2")
				_, _ = w.Write([]byte(`[` + item("2", "3") + `,` + item("1", "2") + `]`))
			case "/repos/acme/app/issues/2/dependencies":
				_, _ = w.Write([]byte(`[{"number":1,"repository":{"full_name":"Acme/App"}},{"number":1,"repository":{"full_name":"acme/otra"}}]`))
			case "/repos/acme/app/issues/1/dependencies":
				w.WriteHeader(http.StatusForbidden) // dependencias apagadas o sin permiso: el issue entra igual
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()
		e.mgr.GiteaBase = srv.URL
		r := e.run(t, issueimport.StartInput{Kind: issueimport.KindGitea, Server: "https://git.ejemplo.test"})
		if r.Status != issueimport.Done || r.Created != 2 || r.Relations != 1 {
			t.Fatalf("resumen = %+v", r)
		}
		if all := strings.Join(r.Omitted, "\n"); !strings.Contains(all, "las relaciones de 1 issues") {
			t.Fatalf("fuera = %q", all)
		}
	})
}
