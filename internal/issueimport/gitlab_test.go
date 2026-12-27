package issueimport_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"jighub/internal/conv"
	"jighub/internal/issueimport"
	"jighub/internal/issues"
)

const glProject = "acme/sub/app" // con subgrupo: la ruta va con %2F en la API

// fakeGitLab imita la parte de la API v4 que usa la importación.
type fakeGitLab struct {
	mu       sync.Mutex
	issues   []map[string]any
	notes    map[int][]map[string]any
	awards   map[int][]map[string]any // reacciones de cada issue
	perPage  int
	budget   int // peticiones antes de agotar el límite; 0 = sin límite
	served   int
	noIssues bool
	private  bool     // las notas piden token, como en gitlab.com
	tokens   []string // PRIVATE-TOKEN recibidos
	bearers  []string // Authorization recibidos (debe quedar vacío)
	agents   []string
	paths    []string // URI tal cual la envió el cliente
	srv      *httptest.Server
}

func newFakeGL(t *testing.T) *fakeGitLab {
	f := &fakeGitLab{notes: map[int][]map[string]any{}, perPage: 2}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeGitLab) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tokens = append(f.tokens, r.Header.Get("PRIVATE-TOKEN"))
	f.bearers = append(f.bearers, r.Header.Get("Authorization"))
	f.agents = append(f.agents, r.Header.Get("User-Agent"))
	f.paths = append(f.paths, r.URL.RequestURI())
	f.served++
	if f.budget > 0 && f.served > f.budget {
		w.Header().Set("RateLimit-Remaining", "0")
		w.Header().Set("RateLimit-Reset", strconv.FormatInt(time.Now().Add(40*time.Second).Unix(), 10))
		w.Header().Set("Retry-After", "40")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"message":"Retry later"}`))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	esc := r.URL.EscapedPath()
	root := "/api/v4/projects/" + strings.ReplaceAll(glProject, "/", "%2F")
	switch {
	case esc == root:
		_ = json.NewEncoder(w).Encode(map[string]any{"path_with_namespace": glProject, "issues_enabled": !f.noIssues})
	case strings.HasPrefix(esc, "/api/v4/projects/acme%2Fsub%2Fprivado"):
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"404 Project Not Found"}`))
	case esc == root+"/issues_statistics":
		open := 0
		for _, i := range f.issues {
			if i["state"] == "opened" {
				open++
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"statistics": map[string]any{"counts": map[string]any{"all": len(f.issues), "opened": open, "closed": len(f.issues) - open}}})
	case esc == root+"/issues":
		state := r.URL.Query().Get("state")
		var all []map[string]any
		for _, i := range f.issues {
			if state == "all" || (state == "opened" && i["state"] == "opened") {
				all = append(all, i)
			}
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if page == 0 {
			page = 1
		}
		from, to := (page-1)*f.perPage, page*f.perPage
		if from > len(all) {
			from = len(all)
		}
		if to > len(all) {
			to = len(all)
		}
		if to < len(all) {
			w.Header().Set("X-Next-Page", strconv.Itoa(page+1))
			// La cabecera Link apunta a otro host, como detrás de un proxy: el cliente no debe seguirla.
			w.Header().Set("Link", `<https://publico.invalid/x?page=`+strconv.Itoa(page+1)+`>; rel="next"`)
		}
		_ = json.NewEncoder(w).Encode(all[from:to])
	case strings.HasPrefix(esc, root+"/issues/") && strings.HasSuffix(esc, "/links"):
		_, _ = w.Write([]byte("[]"))
	case strings.HasPrefix(esc, root+"/issues/") && strings.HasSuffix(esc, "/notes"):
		if f.private && r.Header.Get("PRIVATE-TOKEN") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		n, _ := strconv.Atoi(strings.Split(esc, "/")[len(strings.Split(esc, "/"))-2])
		_ = json.NewEncoder(w).Encode(f.notes[n])
	case strings.HasPrefix(esc, root+"/issues/") && strings.HasSuffix(esc, "/award_emoji"):
		if f.private && r.Header.Get("PRIVATE-TOKEN") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		n, _ := strconv.Atoi(strings.Split(esc, "/")[len(strings.Split(esc, "/"))-2])
		_ = json.NewEncoder(w).Encode(f.awards[n])
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func glIssue(iid int, state, body string, notes int, created, updated time.Time) map[string]any {
	i := map[string]any{
		"iid": iid, "id": 9000 + iid, "title": fmt.Sprintf("Issue %d de GitLab", iid), "description": body, "state": state,
		"web_url": fmt.Sprintf("https://gitlab.example/%s/-/issues/%d", glProject, iid), "author": map[string]any{"username": "octo-cat"},
		"labels": []any{}, "milestone": nil, "assignees": []any{}, "user_notes_count": notes, "confidential": false,
		"created_at": created.UTC().Format("2006-01-02T15:04:05.000Z"), "updated_at": updated.UTC().Format("2006-01-02T15:04:05.000Z"),
		"closed_at": nil, "closed_by": nil, "moved_to_id": nil, "duplicated_to_id": nil,
	}
	if state == "closed" {
		i["closed_at"] = updated.UTC().Format("2006-01-02T15:04:05.000Z")
		i["closed_by"] = map[string]any{"username": "maint"}
	}
	return i
}

func seedGL(f *fakeGitLab) {
	t0 := time.Date(2024, 3, 1, 10, 0, 0, 0, time.UTC)
	i1 := glIssue(1, "opened", "Falla el login, mira #7 y @ana, ver `#8`\n\n```\n#9 @ana\n```", 2, t0, t0.Add(48*time.Hour))
	i1["labels"] = []any{
		map[string]any{"name": "bug", "color": "#d73a4a", "description": "Algo no funciona"},
		map[string]any{"name": "Área: login, \"web\"", "color": "#0e8a16", "description": "Todo lo del login"},
		map[string]any{"name": "corto", "color": "#fff"},
	}
	i1["milestone"] = map[string]any{"title": "v1.0", "description": "Primera", "state": "active", "due_date": "2024-06-30"}
	i1["assignees"] = []any{map[string]any{"username": "ana"}, map[string]any{"username": "fuera"}}
	conf := glIssue(2, "opened", "secreto", 0, t0.Add(time.Hour), t0.Add(time.Hour))
	conf["confidential"] = true
	i3 := glIssue(3, "closed", "", 0, t0.Add(2*time.Hour), t0.Add(72*time.Hour))
	i3["moved_to_id"] = 77
	i4 := glIssue(4, "closed", "Listo", 1, t0.Add(3*time.Hour), t0.Add(96*time.Hour))
	i4["milestone"] = map[string]any{"title": "v1.0", "state": "active"}
	i5 := glIssue(5, "opened", "otro", 0, t0.Add(4*time.Hour), t0.Add(5*time.Hour))
	f.issues = []map[string]any{i1, conf, i3, i4, i5}
	note := func(id int, body, user string, at string, system, internal bool) map[string]any {
		return map[string]any{"id": id, "body": body, "author": map[string]any{"username": user}, "created_at": at, "updated_at": at, "system": system, "internal": internal}
	}
	f.notes[1] = []map[string]any{
		note(100, "added ~1 label", "octo-cat", "2024-03-02T08:00:00.000Z", true, false),
		note(101, "Yo también, ver #1 y @ana", "otra", "2024-03-02T09:00:00.000Z", false, false),
		note(105, "nota interna", "maint", "2024-03-02T09:30:00.000Z", false, true),
		{"id": 106, "body": "nota confidencial", "author": map[string]any{"username": "maint"}, "created_at": "2024-03-02T09:45:00.000Z", "updated_at": "2024-03-02T09:45:00.000Z", "system": false, "confidential": true},
		note(102, "<script>alert(1)</script> hola", "octo-cat", "2024-03-03T09:00:00.000Z", false, false),
	}
	f.notes[4] = []map[string]any{note(401, "ok", "maint", "2024-03-05T09:00:00.000Z", false, false)}
}

func (e env) runGL(t *testing.T, f *fakeGitLab, in issueimport.StartInput) issueimport.Run {
	t.Helper()
	in.Kind, in.Repo, in.Server, in.By = issueimport.KindGitLab, glProject, f.srv.URL, "ana"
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

func TestGitLabImportEndToEnd(t *testing.T) {
	e := setup(t)
	f := newFakeGL(t)
	seedGL(f)
	ctx := context.Background()
	r := e.runGL(t, f, issueimport.StartInput{IncludeClosed: true, Token: "glpat-secreto_de_prueba"})
	if r.Status != issueimport.Done || r.Kind != issueimport.KindGitLab || r.Name != "GitLab" || r.Repo != glProject || r.Created != 4 || r.Skipped != 1 || r.Failed != 0 || r.Comments != 3 || r.Total != 4 {
		t.Fatalf("resumen = %+v", r)
	}
	// Sin el confidencial: 4 issues (1, 3, 4, 5) con los números 1..4 del proyecto, en el orden de origen.
	i1, err := e.svc.Load(ctx, e.cp, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !i1.Open() || i1.Title != "Issue 1 de GitLab" || i1.Author.Name != "gitlab:octo-cat" || i1.Author.Kind != "system" {
		t.Fatalf("issue 1 = %+v", i1)
	}
	if !i1.CreatedAt.Equal(time.Date(2024, 3, 1, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("fecha original perdida: %v", i1.CreatedAt)
	}
	if i1.MilestoneTitle != "v1.0" || len(i1.Labels) != 3 {
		t.Fatalf("hito/etiquetas: %q %v", i1.MilestoneTitle, i1.Labels)
	}
	colors := map[string]string{}
	for _, l := range i1.Labels {
		colors[l.Name] = l.Color
	}
	// «bug» ya está entre las etiquetas de la organización y conserva su color; las que se crean traen el del origen.
	if colors["bug"] != "dc2626" || colors["corto"] != "ffffff" {
		t.Fatalf("colores = %v", colors)
	}
	for n, c := range colors {
		if strings.HasPrefix(n, "Área: login") && (strings.ContainsAny(n, "\",") || c != "0e8a16") {
			t.Fatalf("etiqueta sin sanear: %q %s", n, c)
		}
	}
	ms, _ := e.svc.Milestones(ctx, e.cp)
	if len(ms) != 1 || ms[0].Due == nil || ms[0].Due.Format("2006-01-02") != "2024-06-30" || ms[0].Open != 1 || ms[0].Closed != 1 {
		t.Fatalf("hitos = %+v", ms)
	}
	if len(i1.Assignees) != 1 || i1.Assignees[0].Name != "ana" {
		t.Fatalf("asignados = %+v", i1.Assignees)
	}
	i2, _ := e.svc.Load(ctx, e.cp, 2) // #3 de GitLab: trasladado, no se hará
	i3, _ := e.svc.Load(ctx, e.cp, 3) // #4 de GitLab
	if i2.Open() || i2.CloseReason != issues.NotPlanned || i3.CloseReason != issues.Resolved || i3.ClosedAt == nil || !i3.ClosedAt.Equal(time.Date(2024, 3, 5, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("cierres: %+v %+v", i2, i3)
	}
	// El confidencial no está: ni su texto en ningún issue.
	for n := 1; n <= 4; n++ {
		if it, _ := e.svc.Load(ctx, e.cp, n); it.Title == "Issue 2 de GitLab" {
			t.Fatal("se importó un issue confidencial")
		}
	}
	c1, err := e.conv.Load(ctx, issues.Subject(e.cp, 1), conv.Viewer{})
	if err != nil {
		t.Fatal(err)
	}
	desc := c1.Description.HTML
	for _, want := range []string{"Importado de", `href="https://gitlab.example/acme/sub/app/-/issues/1"`, "acme/sub/app#1", "en GitLab el 2024-03-01", "@fuera", "#7", "<code>#8</code>", "#9 @ana", "son de GitLab"} {
		if !strings.Contains(desc, want) {
			t.Fatalf("falta %q en la descripción:\n%s", want, desc)
		}
	}
	if strings.Contains(desc, "ref ref-") {
		t.Fatalf("una referencia de GitLab se enlazó: %s", desc)
	}
	// Comentarios: sin notas del sistema ni internas, con su autoría y enlace al original.
	var threads []*conv.Thread
	for _, en := range c1.Entries {
		if en.Thread != nil {
			threads = append(threads, en.Thread)
		}
	}
	if len(threads) != 2 {
		t.Fatalf("hilos = %d, quería 2 (sin la nota del sistema ni la interna)", len(threads))
	}
	first := threads[0].Root
	if first.Author.Name != "gitlab:otra" || first.Author.Kind != "system" || !first.CreatedAt.Equal(time.Date(2024, 3, 2, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("comentario 1 = %+v", first)
	}
	if !strings.Contains(first.HTML, "-/issues/1#note_101") || strings.Contains(first.HTML, "ref ref-") || first.CanEdit {
		t.Fatalf("html del comentario: %s", first.HTML)
	}
	if second := threads[1].Root; strings.Contains(second.HTML, "<script") {
		t.Fatalf("HTML crudo sin escapar: %s", second.HTML)
	}
	// El token viajó en la cabecera de GitLab y a nada más; las rutas van codificadas; el agente es genérico.
	if len(f.tokens) == 0 {
		t.Fatal("no hubo peticiones")
	}
	for i, tok := range f.tokens {
		if tok != "glpat-secreto_de_prueba" || f.bearers[i] != "" {
			t.Fatalf("petición %d con PRIVATE-TOKEN %q y Authorization %q", i, tok, f.bearers[i])
		}
		if f.agents[i] != "jighub-import" {
			t.Fatalf("User-Agent = %q", f.agents[i])
		}
		if p := f.paths[i]; strings.Contains(p, "glpat") || !strings.HasPrefix(p, "/api/v4/projects/acme%2Fsub%2Fapp") {
			t.Fatalf("ruta inesperada: %s", p)
		}
	}
	if strings.Contains(fmt.Sprintf("%+v", r), "glpat") {
		t.Fatal("el resumen lleva el token")
	}
	// Pidió páginas con page=1, 2… y comentarios solo de los issues que los tienen.
	var pages, notes int
	for _, p := range f.paths {
		if strings.Contains(p, "/issues?") {
			pages++
			if !strings.Contains(p, "state=all") || !strings.Contains(p, "with_labels_details=true") || !strings.Contains(p, "order_by=created_at") {
				t.Fatalf("consulta de issues: %s", p)
			}
		}
		if strings.Contains(p, "/notes") {
			notes++
		}
	}
	if pages != 3 || notes != 2 {
		t.Fatalf("páginas = %d (quería 3 con 5 issues de 2 en 2), comentarios = %d (quería 2)", pages, notes)
	}
}

func TestGitLabReimportIsIdempotentAndPicksUpNews(t *testing.T) {
	e := setup(t)
	f := newFakeGL(t)
	seedGL(f)
	ctx := context.Background()
	first := e.runGL(t, f, issueimport.StartInput{IncludeClosed: true})
	if first.Created != 4 {
		t.Fatalf("primera = %+v", first)
	}
	second := e.runGL(t, f, issueimport.StartInput{IncludeClosed: true})
	if second.Created != 0 || second.Updated != 0 || second.Unchanged != 4 || second.Comments != 0 {
		t.Fatalf("repetir no debe cambiar nada: %+v", second)
	}
	f.mu.Lock()
	t1 := time.Date(2024, 4, 1, 10, 0, 0, 0, time.UTC)
	f.issues[0]["user_notes_count"] = 3
	f.issues[0]["updated_at"] = t1.Format("2006-01-02T15:04:05.000Z")
	f.notes[1] = append(f.notes[1], map[string]any{"id": 103, "body": "nuevo", "author": map[string]any{"username": "octo-cat"}, "created_at": t1.Format("2006-01-02T15:04:05.000Z"), "system": false})
	f.issues[4] = glIssue(5, "closed", "otro", 0, time.Date(2024, 3, 1, 14, 0, 0, 0, time.UTC), t1.Add(time.Hour))
	f.issues = append(f.issues, glIssue(6, "opened", "nuevo", 0, t1, t1))
	f.mu.Unlock()

	third := e.runGL(t, f, issueimport.StartInput{IncludeClosed: true})
	if third.Created != 1 || third.Updated != 2 || third.Unchanged != 2 || third.Comments != 1 {
		t.Fatalf("tercera = %+v", third)
	}
	if n, _ := e.conv.Counts(ctx, e.cp, "issue", []string{"1"}); n["1"] != 3 {
		t.Fatalf("comentarios = %v", n)
	}
	i4, _ := e.svc.Load(ctx, e.cp, 4) // #5 de GitLab
	if i4.Open() || i4.CloseReason != issues.Resolved || i4.ClosedAt == nil || !i4.ClosedAt.Equal(t1.Add(time.Hour)) {
		t.Fatalf("estado no actualizado: %+v", i4)
	}
	if _, err := e.svc.Load(ctx, e.cp, 5); err != nil {
		t.Fatal(err)
	}
}

func TestGitLabNotesMissedWithoutTokenArriveWithOne(t *testing.T) {
	e := setup(t)
	f := newFakeGL(t)
	seedGL(f)
	f.private = true
	if first := e.runGL(t, f, issueimport.StartInput{IncludeClosed: true}); first.Created != 4 || first.Comments != 0 {
		t.Fatalf("sin token = %+v", first)
	}
	second := e.runGL(t, f, issueimport.StartInput{IncludeClosed: true, Token: "glpat-x"})
	if second.Created != 0 || second.Updated != 2 || second.Unchanged != 2 || second.Comments != 3 {
		t.Fatalf("con token = %+v", second)
	}
	third := e.runGL(t, f, issueimport.StartInput{IncludeClosed: true, Token: "glpat-x"})
	if third.Updated != 0 || third.Unchanged != 4 || third.Comments != 0 {
		t.Fatalf("repetir = %+v", third)
	}
}

func TestGitLabOnlyOpenByDefault(t *testing.T) {
	e := setup(t)
	f := newFakeGL(t)
	seedGL(f)
	r := e.runGL(t, f, issueimport.StartInput{})
	// Abiertos: 1, el confidencial (saltado) y 5.
	if r.Status != issueimport.Done || r.Created != 2 || r.Skipped != 1 {
		t.Fatalf("solo abiertos = %+v", r)
	}
	for _, p := range f.paths {
		if strings.Contains(p, "/issues?") && !strings.Contains(p, "state=opened") {
			t.Fatalf("pidió cerrados sin que se pidiera: %s", p)
		}
	}
}

func TestGitLabRateLimitStopsAndResumes(t *testing.T) {
	e := setup(t)
	f := newFakeGL(t)
	seedGL(f)
	f.budget = 6 // proyecto, estadísticas, una página y las notas, reacciones y enlaces de su primer issue
	r := e.runGL(t, f, issueimport.StartInput{IncludeClosed: true})
	if r.Status != issueimport.RateLimited || !strings.HasPrefix(r.Message, "GitLab agotó el límite") || !strings.Contains(r.Message, "Se libera a las") || r.ResetAt.IsZero() {
		t.Fatalf("debía parar por el límite: %+v", r)
	}
	if r.Created != 1 {
		t.Fatalf("lo ya leído se guarda: %+v", r)
	}
	f.mu.Lock()
	f.budget, f.served = 0, 0
	f.mu.Unlock()
	r2 := e.runGL(t, f, issueimport.StartInput{IncludeClosed: true})
	if r2.Status != issueimport.Done || r.Created+r2.Created != 4 {
		t.Fatalf("segunda = %+v primera = %+v", r2, r)
	}
}

func TestGitLabStartErrors(t *testing.T) {
	e := setup(t)
	f := newFakeGL(t)
	seedGL(f)
	ctx := context.Background()
	start := func(server, repo string) error {
		_, err := e.mgr.Start(ctx, e.cp, issueimport.StartInput{Kind: issueimport.KindGitLab, Server: server, Repo: repo})
		return err
	}
	for _, bad := range []string{"", "solo", "a/../b", "a/b c", "https://", "a/.git", "-a/b", strings.Repeat("a/", 25) + "b"} {
		if err := start(f.srv.URL, bad); !errors.Is(err, issueimport.ErrRepoName) {
			t.Fatalf("%q: %v", bad, err)
		}
	}
	for _, bad := range []string{
		"https://gitlab.com/grupo/proyecto?x=1", "https://u:p@gitlab.com/grupo/proyecto/-/issues",
		"https://gitlab.com/grupo/proyecto/-/issues?private_token=glpat-x",
	} {
		if err := start("", bad); !errors.Is(err, issueimport.ErrRepoName) {
			t.Fatalf("%q: %v", bad, err)
		}
	}
	for _, bad := range []string{"http://gitlab.example.com", "ftp://gitlab.com", "https://user:pw@gitlab.com", "https://gitlab.com/?x=1"} {
		if err := start(bad, glProject); !errors.Is(err, issueimport.ErrServer) {
			t.Fatalf("servidor %q: %v", bad, err)
		}
	}
	if err := start(f.srv.URL, "acme/sub/privado"); !errors.Is(err, issueimport.ErrNotFound) {
		t.Fatalf("privado: %v", err)
	}
	f.mu.Lock()
	f.noIssues = true
	f.mu.Unlock()
	if err := start(f.srv.URL, glProject); !errors.Is(err, issueimport.ErrNotFound) || !strings.Contains(err.Error(), "desactivados") {
		t.Fatalf("sin issues: %v", err)
	}
}

func TestParseGitLab(t *testing.T) {
	for _, c := range []struct{ server, in, wantServer, wantPath string }{
		{"", "grupo/proyecto", "https://gitlab.com", "grupo/proyecto"},
		{"", " grupo/sub/otro/proyecto.git ", "https://gitlab.com", "grupo/sub/otro/proyecto"},
		{"", "https://gitlab.com/grupo/sub/proyecto/-/issues?state=opened", "https://gitlab.com", "grupo/sub/proyecto"},
		{"", "gitlab.com/Grupo/Proyecto/", "https://gitlab.com", "Grupo/Proyecto"},
		{"git.empresa.com", "git.empresa.com/eq/app", "https://git.empresa.com", "eq/app"},
		{"https://git.empresa.com/", "eq/app", "https://git.empresa.com", "eq/app"},
		{"https://gitlab.com", "https://otro.empresa.com/eq/app", "https://otro.empresa.com", "eq/app"},
		{"http://localhost:8080", "eq/app", "http://localhost:8080", "eq/app"},
		{"http://127.0.0.1:9", "eq/app", "http://127.0.0.1:9", "eq/app"},
		{"https://git.empresa.com/gitlab", "eq/app", "https://git.empresa.com/gitlab", "eq/app"},
		{"https://git.empresa.com/gitlab", "https://git.empresa.com/gitlab/eq/sub/app", "https://git.empresa.com/gitlab", "eq/sub/app"},
		{"", "https://git.empresa.com/gitlab//eq/app", "https://git.empresa.com/gitlab", "eq/app"},
	} {
		got, err := issueimport.ParseGitLab(c.server, c.in)
		if err != nil || got.Server != c.wantServer || got.Path != c.wantPath {
			t.Fatalf("%q %q -> %+v %v", c.server, c.in, got, err)
		}
	}
	if p, _ := issueimport.ParseGitLab("", "Grupo/Sub/Proyecto"); p.Source() != "gitlab.com/grupo/sub/proyecto" {
		t.Fatal(p.Source())
	}
	if p, _ := issueimport.ParseGitLab("http://127.0.0.1:4000", "a/b"); p.Source() != "127.0.0.1:4000/a/b" {
		t.Fatal(p.Source())
	}
	// Origen distinto, clave distinta: el mismo proyecto de dos servidores no se mezcla.
	a, _ := issueimport.ParseGitLab("https://uno.com", "g/p")
	b, _ := issueimport.ParseGitLab("https://dos.com", "g/p")
	if a.Source() == b.Source() {
		t.Fatal("dos servidores comparten clave")
	}
}

func TestGitLabClientDoesNotLeakTokenOrFollowRedirects(t *testing.T) {
	var gotToken string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotToken = r.Header.Get("PRIVATE-TOKEN")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/robado", http.StatusFound)
	}))
	defer srv.Close()
	p, err := issueimport.ParseGitLab(srv.URL, "a/b")
	if err != nil {
		t.Fatal(err)
	}
	c := issueimport.NewGitLab("glpat-secreto", p)
	if err := c.Check(context.Background()); err == nil {
		t.Fatal("una redirección a otro host debe fallar")
	}
	if gotToken != "" {
		t.Fatalf("el token llegó a otro host: %q", gotToken)
	}
	if s := fmt.Sprintf("%v %+v %#v", c, c, c); strings.Contains(s, "glpat") {
		t.Fatalf("el cliente imprime su token: %s", s)
	}
}

// El servidor lo escribe quien importa: sin permiso del administrador no se conecta a la red interna.
func TestGitLabImportRefusesInternalServer(t *testing.T) {
	e := setup(t)
	e.mgr.AllowPrivate = false
	for _, server := range []string{"http://127.0.0.1:9", "https://10.0.0.1", "https://192.168.1.10", "https://100.64.0.1", "http://localhost:9"} {
		_, err := e.mgr.Start(context.Background(), e.cp, issueimport.StartInput{Kind: issueimport.KindGitLab, Server: server, Repo: "acme/app", Token: "glpat-x", By: "ana"})
		if !errors.Is(err, issueimport.ErrServer) {
			t.Errorf("%s: %v", server, err)
		}
	}
}

// El token de GitLab va en una cabecera propia que net/http reenvía: una redirección de https a http la mandaría en claro.
func TestRedirectToPlainHTTPIsNotFollowed(t *testing.T) {
	g := issueimport.NewGitLab("glpat-x", issueimport.GitLabProject{Server: "https://gitlab.example", Path: "acme/app"})
	from, _ := http.NewRequest(http.MethodGet, "https://gitlab.example/api/v4/x", nil)
	to, _ := http.NewRequest(http.MethodGet, "http://gitlab.example/api/v4/x", nil)
	if err := g.HTTP.CheckRedirect(to, []*http.Request{from}); !errors.Is(err, http.ErrUseLastResponse) {
		t.Fatalf("redirección a http: %v", err)
	}
}

// Bajo una subruta, Ref vuelve a dar el mismo proyecto y una redirección fuera de ella no se sigue.
func TestGitLabSubpath(t *testing.T) {
	p := issueimport.GitLabProject{Server: "https://empresa.example/gitlab", Path: "eq/app"}
	if got, err := issueimport.ParseGitLab("", p.Ref()); err != nil || got != p {
		t.Fatalf("Ref %q -> %+v %v", p.Ref(), got, err)
	}
	for _, bad := range []string{"https://h.example/a/b/c/d/e", "https://h.example/a%2Fb", "https://h.example/../x"} {
		if _, err := issueimport.ParseGitLabServer(bad); err == nil {
			t.Errorf("se admitió %s", bad)
		}
	}
	g := issueimport.NewGitLab("glpat-x", p)
	from, _ := http.NewRequest(http.MethodGet, "https://empresa.example/gitlab/api/v4/x", nil)
	to, _ := http.NewRequest(http.MethodGet, "https://empresa.example/otra/x", nil)
	if err := g.HTTP.CheckRedirect(to, []*http.Request{from}); !errors.Is(err, http.ErrUseLastResponse) {
		t.Fatalf("redirección fuera de la subruta: %v", err)
	}
}
