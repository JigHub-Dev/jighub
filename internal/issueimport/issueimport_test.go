package issueimport_test

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/issueimport"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// fakeGitHub imita la parte de la API REST que usa la importación.
type fakeGitHub struct {
	mu       sync.Mutex
	issues   []map[string]any
	comments map[int][]map[string]any
	perPage  int
	budget   int // peticiones antes de agotar el límite; 0 = sin límite
	served   int
	reset    time.Time
	tokens   []string // Authorization recibidos
	agents   []string // User-Agent recibidos
	paths    []string
	// noRepoList quita la lista de comentarios de todo el repositorio, y repoPages la corta a partir de esa página, como hace
	// GitHub en las muy largas.
	noRepoList bool
	repoPages  int
	searchOff  bool
	srv        *httptest.Server
}

func newFake(t *testing.T) *fakeGitHub {
	f := &fakeGitHub{comments: map[int][]map[string]any{}, perPage: 2, reset: time.Now().Add(37 * time.Minute)}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeGitHub) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tokens = append(f.tokens, r.Header.Get("Authorization"))
	f.agents = append(f.agents, r.Header.Get("User-Agent"))
	f.paths = append(f.paths, r.URL.RequestURI())
	isSearch := strings.HasPrefix(r.URL.Path, "/search/")
	if !isSearch {
		f.served++
		if f.budget > 0 && f.served > f.budget {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(f.reset.Unix(), 10))
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
			return
		}
		rem := 59
		if f.budget > 0 {
			rem = f.budget - f.served
		}
		w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(rem))
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(f.reset.Unix(), 10))
	}
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == "/repos/acme/app":
		_ = json.NewEncoder(w).Encode(map[string]any{"full_name": "acme/app", "has_issues": true})
	case r.URL.Path == "/repos/acme/privado":
		w.WriteHeader(http.StatusNotFound)
	case isSearch:
		if f.searchOff {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		n := 0
		open := strings.Contains(r.URL.Query().Get("q"), "is:open")
		for _, i := range f.issues {
			if i["pull_request"] == nil && (!open || i["state"] == "open") {
				n++
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"total_count": n})
	case r.URL.Path == "/repos/acme/app/issues":
		state := r.URL.Query().Get("state")
		var all []map[string]any
		for _, i := range f.issues {
			if state == "all" || i["state"] == state {
				all = append(all, i)
			}
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if page == 0 {
			page = 1
		}
		from := (page - 1) * f.perPage
		to := from + f.perPage
		if from > len(all) {
			from = len(all)
		}
		if to > len(all) {
			to = len(all)
		}
		if to < len(all) {
			q := r.URL.Query()
			q.Set("page", strconv.Itoa(page+1))
			w.Header().Set("Link", fmt.Sprintf(`<%s%s?%s>; rel="next", <%s%s?page=9>; rel="last"`, f.srv.URL, r.URL.Path, q.Encode(), f.srv.URL, r.URL.Path))
		}
		_ = json.NewEncoder(w).Encode(all[from:to])
	case r.URL.Path == "/repos/acme/app/issues/comments" && !f.noRepoList:
		f.repoComments(w, r)
	case strings.HasPrefix(r.URL.Path, "/repos/acme/app/issues/") && strings.HasSuffix(r.URL.Path, "/comments") && r.URL.Path != "/repos/acme/app/issues/comments":
		n, _ := strconv.Atoi(strings.Split(r.URL.Path, "/")[5])
		_ = json.NewEncoder(w).Encode(f.comments[n])
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// repoComments da los comentarios de todos los issues, por fecha de creación, desde los puestos al día después de `since`.
func (f *fakeGitHub) repoComments(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	since, _ := time.Parse(time.RFC3339, q.Get("since"))
	var all []map[string]any
	for n, list := range f.comments {
		for _, c := range list {
			at, _ := c["updated_at"].(string)
			if at == "" {
				at, _ = c["created_at"].(string)
			}
			if updated, _ := time.Parse(time.RFC3339, at); !updated.After(since) {
				continue
			}
			out := maps.Clone(c)
			out["issue_url"] = f.srv.URL + "/repos/acme/app/issues/" + strconv.Itoa(n)
			all = append(all, out)
		}
	}
	slices.SortFunc(all, func(a, b map[string]any) int {
		at, bt := a["created_at"].(string), b["created_at"].(string)
		return cmp.Or(cmp.Compare(at, bt), cmp.Compare(fmt.Sprintf("%012v", a["id"]), fmt.Sprintf("%012v", b["id"])))
	})
	page, _ := strconv.Atoi(q.Get("page"))
	page = max(page, 1)
	if f.repoPages > 0 && page > f.repoPages {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"message":"pagination is limited for this resource"}`))
		return
	}
	from, to := min((page-1)*f.perPage, len(all)), min(page*f.perPage, len(all))
	if to < len(all) {
		q.Set("page", strconv.Itoa(page+1))
		w.Header().Set("Link", fmt.Sprintf(`<%s%s?%s>; rel="next"`, f.srv.URL, r.URL.Path, q.Encode()))
	}
	_ = json.NewEncoder(w).Encode(all[from:to])
}

func ghIssue(n int, state, reason, body string, comments int, created, updated time.Time) map[string]any {
	i := map[string]any{
		"number": n, "title": fmt.Sprintf("Issue %d de GitHub", n), "body": body, "state": state, "state_reason": nil,
		"html_url": fmt.Sprintf("https://github.com/acme/app/issues/%d", n), "user": map[string]any{"login": "octo-cat"},
		"labels": []any{}, "milestone": nil, "assignees": []any{}, "comments": comments,
		"created_at": created.UTC().Format(time.RFC3339), "updated_at": updated.UTC().Format(time.RFC3339), "closed_at": nil, "closed_by": nil,
	}
	if state == "closed" {
		i["closed_at"] = updated.UTC().Format(time.RFC3339)
		i["closed_by"] = map[string]any{"login": "maint"}
		if reason != "" {
			i["state_reason"] = reason
		}
	}
	return i
}

type env struct {
	svc  *issues.Service
	mgr  *issueimport.Manager
	q    *store.Queries
	cp   conv.Project
	proj store.Project
	conv *conv.Service
	fake *fakeGitHub
}

func setup(t *testing.T) env {
	t.Helper()
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"}); err != nil {
		t.Fatal(err)
	}
	c := conv.New(pool, q)
	svc := issues.New(pool, q, c, labels.New(q, c))
	f := newFake(t)
	m := issueimport.NewManager(svc)
	m.GitHubBase = f.srv.URL
	m.AllowPrivate = true // los GitLab falsos escuchan en loopback
	return env{svc: svc, mgr: m, q: q, proj: p, conv: c, fake: f, cp: conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "app"}}
}

func (e env) run(t *testing.T, in issueimport.StartInput) issueimport.Run {
	t.Helper()
	if in.Repo == "" {
		in.Repo = "acme/app"
	}
	if in.Kind == "" {
		in.Kind = issueimport.KindGitHub
	}
	in.By = "ana"
	r, err := e.mgr.Start(context.Background(), e.cp, in)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if !e.mgr.Wait(r.ID, 10*time.Second) {
		t.Fatal("la importación no terminó")
	}
	out, _ := e.mgr.Get(r.ID)
	return out
}

func seed(f *fakeGitHub) {
	t0 := time.Date(2024, 3, 1, 10, 0, 0, 0, time.UTC)
	i1 := ghIssue(1, "open", "", "Falla el login, mira #7 y @ana, ver `#8`\n\n```\n#9 @ana\n```", 2, t0, t0.Add(48*time.Hour))
	i1["labels"] = []any{map[string]any{"name": "bug", "color": "d73a4a"}, map[string]any{"name": "Área: login, \"web\"", "color": "0e8a16", "description": "Todo lo del login"}}
	i1["milestone"] = map[string]any{"title": "v1.0", "description": "Primera", "state": "open", "due_on": "2024-06-30T00:00:00Z"}
	i1["assignees"] = []any{map[string]any{"login": "ana"}, map[string]any{"login": "fuera"}}
	pr := ghIssue(2, "open", "", "es un PR", 0, t0.Add(time.Hour), t0.Add(time.Hour))
	pr["pull_request"] = map[string]any{"url": "x"}
	i3 := ghIssue(3, "closed", "not_planned", "", 0, t0.Add(2*time.Hour), t0.Add(72*time.Hour))
	i4 := ghIssue(4, "closed", "completed", "Listo", 1, t0.Add(3*time.Hour), t0.Add(96*time.Hour))
	i4["milestone"] = map[string]any{"title": "v1.0", "state": "open"}
	i5 := ghIssue(5, "open", "", "otro", 0, t0.Add(4*time.Hour), t0.Add(5*time.Hour))
	f.issues = []map[string]any{i1, pr, i3, i4, i5}
	f.comments[1] = []map[string]any{
		{"id": 101, "body": "Yo también, ver #1 y @ana", "html_url": "https://github.com/acme/app/issues/1#issuecomment-101", "user": map[string]any{"login": "otra[bot]"}, "created_at": "2024-03-02T09:00:00Z", "updated_at": "2024-03-02T09:00:00Z"},
		{"id": 102, "body": "<script>alert(1)</script> hola", "html_url": "https://github.com/acme/app/issues/1#issuecomment-102", "user": map[string]any{"login": "octo-cat"}, "created_at": "2024-03-03T09:00:00Z", "updated_at": "2024-03-03T09:00:00Z"},
	}
	f.comments[4] = []map[string]any{{"id": 401, "body": "ok", "html_url": "https://github.com/acme/app/issues/4#issuecomment-401", "user": map[string]any{"login": "maint"}, "created_at": "2024-03-05T09:00:00Z", "updated_at": "2024-03-05T09:00:00Z"}}
}

func TestImportEndToEnd(t *testing.T) {
	e := setup(t)
	seed(e.fake)
	ctx := context.Background()
	r := e.run(t, issueimport.StartInput{IncludeClosed: true, Token: "ghp_secreto_de_prueba"})
	if r.Status != issueimport.Done || r.Created != 4 || r.Skipped != 1 || r.Failed != 0 || r.Comments != 3 || r.Total != 4 {
		t.Fatalf("resumen = %+v", r)
	}
	// Sin PR: 4 issues (1, 3, 4, 5) con los números 1..4 del proyecto, en el orden de origen.
	i1, err := e.svc.Load(ctx, e.cp, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !i1.Open() || i1.Title != "Issue 1 de GitHub" || i1.Author.Name != "github:octo-cat" || i1.Author.Kind != "system" {
		t.Fatalf("issue 1 = %+v", i1)
	}
	if !i1.CreatedAt.Equal(time.Date(2024, 3, 1, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("fecha original perdida: %v", i1.CreatedAt)
	}
	if i1.MilestoneTitle != "v1.0" || len(i1.Labels) != 2 {
		t.Fatalf("hito/etiquetas: %q %v", i1.MilestoneTitle, i1.Labels)
	}
	names := map[string]string{}
	for _, l := range i1.Labels {
		names[l.Name] = l.Color
	}
	if names["bug"] == "" {
		t.Fatalf("etiquetas = %v", names)
	}
	found := false
	for n, c := range names {
		if strings.HasPrefix(n, "Área: login") {
			found = true
			if strings.ContainsAny(n, "\",") || c != "0e8a16" {
				t.Fatalf("etiqueta sin sanear: %q %s", n, c)
			}
		}
	}
	if !found {
		t.Fatalf("falta la etiqueta de área: %v", names)
	}
	ms, _ := e.svc.Milestones(ctx, e.cp)
	if len(ms) != 1 || ms[0].Due == nil || ms[0].Due.Format("2006-01-02") != "2024-06-30" || ms[0].Open != 1 || ms[0].Closed != 1 {
		t.Fatalf("hitos = %+v", ms)
	}
	if len(i1.Assignees) != 1 || i1.Assignees[0].Name != "ana" {
		t.Fatalf("asignados = %+v", i1.Assignees)
	}
	// Estado y motivo.
	i2, _ := e.svc.Load(ctx, e.cp, 2) // #3 de GitHub
	i3, _ := e.svc.Load(ctx, e.cp, 3) // #4 de GitHub
	if i2.Open() || i2.CloseReason != issues.NotPlanned || i3.CloseReason != issues.Resolved || i3.ClosedAt == nil || !i3.ClosedAt.Equal(time.Date(2024, 3, 5, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("cierres: %+v %+v", i2, i3)
	}
	// Texto: referencias sin enlazar, nota al pie con el origen y asignado sin cuenta anotado.
	c1, err := e.conv.Load(ctx, issues.Subject(e.cp, 1), conv.Viewer{})
	if err != nil {
		t.Fatal(err)
	}
	desc := c1.Description.HTML
	for _, want := range []string{"Importado de", `href="https://github.com/acme/app/issues/1"`, "github.com/acme/app#1", "@fuera", "#7", "<code>#8</code>", "#9 @ana"} {
		if !strings.Contains(desc, want) {
			t.Fatalf("falta %q en la descripción:\n%s", want, desc)
		}
	}
	if strings.Contains(desc, "ref ref-") {
		t.Fatalf("una referencia de GitHub se enlazó: %s", desc)
	}
	if !c1.Description.CreatedAt.Equal(i1.CreatedAt) {
		t.Fatalf("la descripción debe llevar la fecha original: %v", c1.Description.CreatedAt)
	}
	// Comentarios: autoría, fecha, enlace al original y HTML crudo sin interpretar.
	var threads []*conv.Thread
	for _, en := range c1.Entries {
		if en.Thread != nil {
			threads = append(threads, en.Thread)
		}
	}
	if len(threads) != 2 {
		t.Fatalf("hilos = %d", len(threads))
	}
	first := threads[0].Root
	if first.Author.Name != "github:otra[bot]" || first.Author.Kind != "system" || !first.CreatedAt.Equal(time.Date(2024, 3, 2, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("comentario 1 = %+v", first)
	}
	if !strings.Contains(first.HTML, "issuecomment-101") || strings.Contains(first.HTML, "ref ref-") || first.CanEdit {
		t.Fatalf("html del comentario: %s", first.HTML)
	}
	if second := threads[1].Root; strings.Contains(second.HTML, "<script") {
		t.Fatalf("HTML crudo sin escapar: %s", second.HTML)
	}
	// El token viajó a la API y a nada más; el agente es genérico.
	for i, a := range e.fake.tokens {
		if a != "Bearer ghp_secreto_de_prueba" {
			t.Fatalf("petición %d con Authorization %q", i, a)
		}
		if e.fake.agents[i] != "jighub-import" {
			t.Fatalf("User-Agent = %q", e.fake.agents[i])
		}
	}
	for _, p := range e.fake.paths {
		if strings.Contains(p, "ghp_") {
			t.Fatalf("el token no puede ir en la URL: %s", p)
		}
	}
	if strings.Contains(fmt.Sprintf("%+v", r), "ghp_") {
		t.Fatal("el resumen lleva el token")
	}
}

func TestReimportIsIdempotentAndPicksUpNews(t *testing.T) {
	e := setup(t)
	seed(e.fake)
	ctx := context.Background()
	first := e.run(t, issueimport.StartInput{IncludeClosed: true})
	if first.Created != 4 {
		t.Fatalf("primera = %+v", first)
	}
	second := e.run(t, issueimport.StartInput{IncludeClosed: true})
	if second.Created != 0 || second.Updated != 0 || second.Unchanged != 4 || second.Comments != 0 {
		t.Fatalf("repetir no debe cambiar nada: %+v", second)
	}
	// Un issue sin comentarios nuevos no pide sus comentarios: una petición de comentarios solo la primera vez.
	var n int
	for _, p := range e.fake.paths {
		if strings.HasSuffix(strings.Split(p, "?")[0], "/comments") {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("peticiones de comentarios = %d, quería 2", n)
	}

	// En GitHub: un comentario nuevo en el 1, el 5 se cierra, y llega un issue nuevo.
	f := e.fake
	f.mu.Lock()
	t1 := time.Date(2024, 4, 1, 10, 0, 0, 0, time.UTC)
	f.issues[0]["comments"] = 3
	f.issues[0]["updated_at"] = t1.Format(time.RFC3339)
	f.comments[1] = append(f.comments[1], map[string]any{"id": 103, "body": "nuevo", "html_url": "https://github.com/acme/app/issues/1#issuecomment-103", "user": map[string]any{"login": "octo-cat"}, "created_at": t1.Format(time.RFC3339), "updated_at": t1.Format(time.RFC3339)})
	f.issues[4] = ghIssue(5, "closed", "completed", "otro", 0, time.Date(2024, 3, 1, 14, 0, 0, 0, time.UTC), t1.Add(time.Hour))
	f.issues = append(f.issues, ghIssue(6, "open", "", "nuevo", 0, t1, t1))
	f.mu.Unlock()

	third := e.run(t, issueimport.StartInput{IncludeClosed: true})
	if third.Created != 1 || third.Updated != 2 || third.Unchanged != 2 || third.Comments != 1 {
		t.Fatalf("tercera = %+v", third)
	}
	if n, _ := e.conv.Counts(ctx, e.cp, "issue", []string{"1"}); n["1"] != 3 {
		t.Fatalf("comentarios = %v", n)
	}
	i4, _ := e.svc.Load(ctx, e.cp, 4) // #5 de GitHub
	if i4.Open() || i4.CloseReason != issues.Resolved || i4.ClosedAt == nil || !i4.ClosedAt.Equal(t1.Add(time.Hour)) {
		t.Fatalf("estado no actualizado: %+v", i4)
	}
	if _, err := e.svc.Load(ctx, e.cp, 6); err == nil {
		t.Fatal("no debía haber más de 5 issues")
	}
	if _, err := e.svc.Load(ctx, e.cp, 5); err != nil {
		t.Fatal(err)
	}
	// Reabierto en GitHub.
	f.mu.Lock()
	f.issues[4] = ghIssue(5, "open", "", "otro", 0, time.Date(2024, 3, 1, 14, 0, 0, 0, time.UTC), t1.Add(2*time.Hour))
	f.mu.Unlock()
	e.run(t, issueimport.StartInput{IncludeClosed: true})
	if i4, _ = e.svc.Load(ctx, e.cp, 4); !i4.Open() {
		t.Fatalf("debió reabrirse: %+v", i4)
	}
}

func TestOnlyOpenByDefaultAndTotalWithoutSearch(t *testing.T) {
	e := setup(t)
	seed(e.fake)
	e.fake.searchOff = true
	r := e.run(t, issueimport.StartInput{})
	if r.Status != issueimport.Done || r.Created != 2 || r.Total != 0 {
		t.Fatalf("solo abiertos = %+v", r)
	}
	for _, p := range e.fake.paths {
		if strings.HasPrefix(p, "/repos/acme/app/issues?") && !strings.Contains(p, "state=open") {
			t.Fatalf("pidió cerrados sin que se pidiera: %s", p)
		}
	}
}

func TestRateLimitStopsAndResumes(t *testing.T) {
	e := setup(t)
	seed(e.fake)
	e.fake.budget = 3 // repo + dos páginas de issues y se acaba
	r := e.run(t, issueimport.StartInput{IncludeClosed: true})
	if r.Status != issueimport.RateLimited || !strings.Contains(r.Message, "Se libera a las") || r.ResetAt.IsZero() {
		t.Fatalf("debía parar por el límite: %+v", r)
	}
	if r.Created == 0 {
		t.Fatalf("lo ya leído se guarda: %+v", r)
	}
	if strings.Contains(r.Message, "60 peticiones por hora sin token") == false {
		t.Fatalf("mensaje: %s", r.Message)
	}
	// Con el cupo libre se completa sin duplicar.
	e.fake.mu.Lock()
	e.fake.budget, e.fake.served = 0, 0
	e.fake.mu.Unlock()
	r2 := e.run(t, issueimport.StartInput{IncludeClosed: true})
	if r2.Status != issueimport.Done || r.Created+r2.Created != 4 {
		t.Fatalf("segunda = %+v primera = %+v", r2, r)
	}
}

func TestStartErrors(t *testing.T) {
	e := setup(t)
	seed(e.fake)
	ctx := context.Background()
	for _, bad := range []string{"", "sin-barra", "a/b/c/d", "../etc/passwd", "acme/app; rm", "https://example.com/acme/app"} {
		if _, err := e.mgr.Start(ctx, e.cp, issueimport.StartInput{Kind: issueimport.KindGitHub, Repo: bad}); !errors.Is(err, issueimport.ErrRepoName) {
			t.Fatalf("%q: %v", bad, err)
		}
	}
	if _, err := e.mgr.Start(ctx, e.cp, issueimport.StartInput{Kind: issueimport.KindGitHub, Repo: "acme/privado"}); !errors.Is(err, issueimport.ErrNotFound) {
		t.Fatalf("privado: %v", err)
	}
	if _, err := e.mgr.Start(ctx, e.cp, issueimport.StartInput{Repo: "acme/app"}); !errors.Is(err, issueimport.ErrOrigin) {
		t.Fatalf("sin origen: %v", err)
	}
}

func TestParseRepo(t *testing.T) {
	for in, want := range map[string]string{
		"acme/app": "acme/app", " Acme/App.git ": "Acme/App", "https://github.com/acme/app/": "acme/app", "github.com/acme/app/issues": "acme/app", "www.github.com/a-b/c.d_e": "a-b/c.d_e",
	} {
		got, err := issueimport.ParseRepo(in)
		if err != nil || got.Full() != want {
			t.Fatalf("%q -> %v %v", in, got, err)
		}
	}
	if r, _ := issueimport.ParseRepo("Acme/App"); r.Source() != "github.com/acme/app" {
		t.Fatal(r.Source())
	}
}

func TestClientDoesNotLeakTokenOrFollowRedirects(t *testing.T) {
	var gotAuth string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/robado", http.StatusFound)
	}))
	defer srv.Close()
	c := issueimport.NewGitHub("ghp_secreto", issueimport.Repo{Owner: "a", Name: "b"})
	c.Base = srv.URL
	if err := c.Check(context.Background()); err == nil {
		t.Fatal("una redirección a otro host debe fallar")
	}
	if gotAuth != "" {
		t.Fatalf("el token llegó a otro host: %q", gotAuth)
	}
	if s := fmt.Sprintf("%v %+v %#v", c, c, c); strings.Contains(s, "ghp_") {
		t.Fatalf("el cliente imprime su token: %s", s)
	}
}
