package migrate

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"jighub/internal/issueimport"
	"jighub/internal/netguard"
	"jighub/internal/onboarding"
)

// Pruebas del origen GitLab contra un servidor falso (httptest): la forma de las respuestas es la de la API v4 de GitLab.

const glTestPath = "acme/sub/app" // con subgrupo: la ruta va con %2F en la API

const glTestToken = "glpat-SECRETO-DE-PRUEBA"

var glTestRoot = "/api/v4/projects/" + strings.ReplaceAll(glTestPath, "/", "%2F")

type glFake struct {
	mu      sync.Mutex
	srv     *httptest.Server
	routes  map[string]func(w http.ResponseWriter, r *http.Request) // por ruta escapada, sin el prefijo del proyecto
	paths   []string                                                // URI tal cual la envió el cliente
	tokens  []string
	bearers []string
}

func newGLFake(t *testing.T) *glFake {
	t.Helper()
	f := &glFake{routes: map[string]func(w http.ResponseWriter, r *http.Request){}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.paths = append(f.paths, r.URL.RequestURI())
		f.tokens = append(f.tokens, r.Header.Get("PRIVATE-TOKEN"))
		f.bearers = append(f.bearers, r.Header.Get("Authorization"))
		h := f.routes[strings.TrimPrefix(r.URL.EscapedPath(), glTestRoot)]
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if h == nil && strings.HasSuffix(r.URL.Path, "/links") {
			_, _ = w.Write([]byte("[]"))
			return
		}
		if !strings.HasPrefix(r.URL.EscapedPath(), glTestRoot) || h == nil {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"404 Not Found"}`))
			return
		}
		h(w, r)
	}))
	t.Cleanup(f.srv.Close)
	f.routes[""] = func(w http.ResponseWriter, r *http.Request) {
		glJSON(w, map[string]any{"path_with_namespace": glTestPath, "web_url": f.srv.URL + "/" + glTestPath, "visibility": "private",
			"issues_enabled": true, "merge_requests_enabled": true})
	}
	return f
}

func glJSON(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) }

// glPaged reparte items de a per por página con X-Next-Page, como GitLab.
func glPaged(per int, items []map[string]any) func(w http.ResponseWriter, r *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if page < 1 {
			page = 1
		}
		from, to := min((page-1)*per, len(items)), min(page*per, len(items))
		if to < len(items) {
			w.Header().Set("X-Next-Page", strconv.Itoa(page+1))
		} else {
			w.Header().Set("X-Next-Page", "")
		}
		glJSON(w, items[from:to])
	}
}

func (f *glFake) provider(t *testing.T, token string) *GitLab {
	t.Helper()
	p, err := issueimport.ParseGitLab(f.srv.URL, glTestPath)
	if err != nil {
		t.Fatal(err)
	}
	return NewGitLab(issueimport.NewGitLab(token, p))
}

func TestGitLabDescribeEncodesPathAndKeepsTokenInHeader(t *testing.T) {
	f := newGLFake(t)
	g := f.provider(t, glTestToken)
	repo, err := g.Describe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if repo.FullName != glTestPath || !repo.Private || !strings.HasSuffix(repo.URL, "/"+glTestPath) {
		t.Fatalf("ficha del proyecto: %+v", repo)
	}
	// Una segunda consulta de lo mismo no gasta otra petición.
	if _, err := g.Describe(context.Background()); err != nil || g.Requests() != 1 {
		t.Fatalf("Describe se pide una vez: %d peticiones, %v", g.Requests(), err)
	}
	if len(f.paths) != 1 || f.paths[0] != glTestRoot {
		t.Fatalf("la ruta del proyecto debe ir con %%2F: %v", f.paths)
	}
	for _, p := range f.paths {
		if strings.Contains(p, glTestToken) {
			t.Fatalf("el token no va en la dirección: %s", p)
		}
	}
	if f.tokens[0] != glTestToken || f.bearers[0] != "" {
		t.Fatalf("el token va solo en PRIVATE-TOKEN: %q / %q", f.tokens[0], f.bearers[0])
	}
}

func TestGitLabLabelsAndMilestones(t *testing.T) {
	f := newGLFake(t)
	f.routes["/labels"] = glPaged(2, []map[string]any{
		{"name": "bug", "color": "#d73a4a", "description": "Algo no funciona"},
		{"name": "corto", "color": "#fff", "description": nil},
		{"name": "Área: login", "color": "#0e8a16", "description": "Todo lo del login"},
	})
	f.routes["/milestones"] = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("state") != "" {
			t.Errorf("sin state se piden todos, no solo los activos: %s", r.URL.RawQuery)
		}
		glJSON(w, []map[string]any{
			{"title": "v1.0", "description": "Primera", "state": "active", "due_date": "2024-06-30"},
			{"title": "v0.9", "description": "", "state": "closed", "due_date": nil},
		})
	}
	g := f.provider(t, "")
	var labels []Label
	if err := g.Labels(context.Background(), func(l Label) error { labels = append(labels, l); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(labels) != 3 || labels[0].Color != "d73a4a" || labels[1].Color != "ffffff" || labels[2].Name != "Área: login" || labels[2].Description != "Todo lo del login" {
		t.Fatalf("etiquetas: %+v", labels)
	}
	var ms []Milestone
	if err := g.Milestones(context.Background(), func(m Milestone) error { ms = append(ms, m); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(ms) != 2 || ms[0].Closed || ms[0].Due == nil || ms[0].Due.Format("2006-01-02") != "2024-06-30" || !ms[1].Closed || ms[1].Due != nil {
		t.Fatalf("hitos: %+v", ms)
	}
	for _, tk := range f.tokens {
		if tk != "" {
			t.Fatalf("sin token no se manda cabecera: %q", tk)
		}
	}
}

func TestGitLabReleasesResolveCommitsAndOrder(t *testing.T) {
	f := newGLFake(t)
	sha1, sha2 := strings.Repeat("a", 40), strings.Repeat("b", 40)
	rel := func(tag, released, commit string, upcoming bool) map[string]any {
		r := map[string]any{"tag_name": tag, "name": "Versión " + tag, "description": "Notas de " + tag + " #7", "created_at": released, "released_at": released,
			"upcoming_release": upcoming, "author": map[string]any{"username": "ana"}, "_links": map[string]any{"self": f.srv.URL + "/" + glTestPath + "/-/releases/" + tag}}
		if commit != "" {
			r["commit"] = map[string]any{"id": commit}
		}
		return r
	}
	// GitLab las devuelve de la más nueva a la más antigua; el motor las quiere en orden de historia.
	f.routes["/releases"] = glPaged(1, []map[string]any{
		rel("v3.0", "2030-01-01T00:00:00Z", sha2, true),
		rel("v2.0", "2024-05-01T00:00:00Z", "", false),
		rel("v1.0", "2024-01-01T00:00:00Z", sha1, false),
	})
	f.routes["/repository/tags/v2.0"] = func(w http.ResponseWriter, r *http.Request) {
		glJSON(w, map[string]any{"name": "v2.0", "commit": map[string]any{"id": sha2}})
	}
	g := f.provider(t, "")
	var got []Release
	if err := g.Releases(context.Background(), func(r Release) error { got = append(got, r); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Tag != "v1.0" || got[1].Tag != "v2.0" || got[2].Tag != "v3.0" {
		t.Fatalf("orden de las versiones: %+v", got)
	}
	if got[0].CommitSHA != sha1 || got[1].CommitSHA != sha2 {
		t.Fatalf("commits: %q %q (el segundo se resuelve por el tag)", got[0].CommitSHA, got[1].CommitSHA)
	}
	if !got[2].Draft || got[0].Draft || got[0].Author != "ana" || !strings.HasSuffix(got[0].URL, "/-/releases/v1.0") || got[0].Body != "Notas de v1.0 #7" {
		t.Fatalf("campos de la versión: %+v", got)
	}
	// La próxima versión no se pide al servidor: no se migra.
	for _, p := range f.paths {
		if strings.Contains(p, "tags/v3.0") {
			t.Fatalf("no hace falta resolver el tag de una próxima versión: %s", p)
		}
	}
}

func TestGitLabMergeRequests(t *testing.T) {
	f := newGLFake(t)
	merge, squash, head := strings.Repeat("1", 40), strings.Repeat("2", 40), strings.Repeat("3", 40)
	mr := func(iid int, state string, extra map[string]any) map[string]any {
		m := map[string]any{"iid": iid, "title": "MR " + strconv.Itoa(iid), "description": "Cierra #5 con @ana", "state": state, "web_url": f.srv.URL + "/" + glTestPath + "/-/merge_requests/" + strconv.Itoa(iid),
			"author": map[string]any{"username": "ana"}, "created_at": "2024-02-01T10:00:00Z", "updated_at": "2024-02-03T10:00:00Z", "closed_at": "2024-02-03T10:00:00Z",
			"source_branch": "arreglo", "target_branch": "main", "labels": []any{map[string]any{"name": "bug", "color": "#d73a4a", "description": "x"}}, "milestone": nil}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	f.routes["/merge_requests"] = func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("state") != "all" || q.Get("order_by") != "created_at" || q.Get("sort") != "asc" || q.Get("with_labels_details") != "true" {
			t.Errorf("consulta de los merge requests: %s", r.URL.RawQuery)
		}
		glPaged(2, []map[string]any{
			mr(1, "merged", map[string]any{"merge_commit_sha": merge, "squash_commit_sha": squash, "sha": head, "merged_at": "2024-02-03T09:00:00Z", "milestone": map[string]any{"title": "v1.0"}}),
			mr(2, "merged", map[string]any{"merge_commit_sha": nil, "squash_commit_sha": squash, "sha": head, "merged_at": "2024-02-03T09:00:00Z"}),
			mr(3, "merged", map[string]any{"merge_commit_sha": nil, "squash_commit_sha": nil, "sha": head, "merged_at": nil}),
			mr(4, "closed", map[string]any{"merge_commit_sha": nil, "sha": head}),
			mr(5, "opened", map[string]any{"closed_at": nil}),
			mr(6, "locked", nil),
		})(w, r)
	}
	g := f.provider(t, "")
	var got []PullRequest
	if err := g.PullRequests(context.Background(), func(p PullRequest) error { got = append(got, p); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("solo los unidos y los cerrados: %d (%+v)", len(got), got)
	}
	if got[0].MergeSHA != merge || got[1].MergeSHA != squash || got[2].MergeSHA != head || got[3].MergeSHA != "" {
		t.Fatalf("SHA de fusión: %q %q %q %q", got[0].MergeSHA, got[1].MergeSHA, got[2].MergeSHA, got[3].MergeSHA)
	}
	if !got[0].Merged || got[3].Merged || got[0].Ref != "!1" || got[0].Display() != "!1" || got[0].Number != 1 {
		t.Fatalf("estado y referencia: %+v", got[0])
	}
	if got[0].Milestone != "v1.0" || len(got[0].Labels) != 1 || got[0].Labels[0].Color != "d73a4a" || got[0].HeadRef != "arreglo" || got[0].BaseRef != "main" {
		t.Fatalf("hito, etiquetas y ramas: %+v", got[0])
	}
	if got[2].MergedAt.IsZero() || got[3].ClosedAt.IsZero() {
		t.Fatalf("fechas: %+v %+v", got[2], got[3])
	}
	if (PullRequest{Number: 9}).Display() != "#9" {
		t.Fatal("sin Ref la referencia es #N")
	}
}

func TestGitLabMergeRequestsDisabledAreSkipped(t *testing.T) {
	f := newGLFake(t)
	f.routes[""] = func(w http.ResponseWriter, r *http.Request) {
		glJSON(w, map[string]any{"path_with_namespace": glTestPath, "visibility": "public", "merge_requests_enabled": false})
	}
	g := f.provider(t, "")
	n := 0
	if err := g.PullRequests(context.Background(), func(PullRequest) error { n++; return nil }); err != nil || n != 0 {
		t.Fatalf("sin merge requests no hay nada que traer: %d, %v", n, err)
	}
	for _, p := range f.paths {
		if strings.Contains(p, "merge_requests") {
			t.Fatalf("no se pide una lista desactivada (daría 403): %s", p)
		}
	}
	if repo, _ := g.Describe(context.Background()); repo.Private {
		t.Fatal("un proyecto público no es privado")
	}
}

func TestGitLabConversation(t *testing.T) {
	f := newGLFake(t)
	f.routes["/merge_requests/7/notes"] = glPaged(2, []map[string]any{
		{"id": 11, "body": "Se ve bien", "author": map[string]any{"username": "luis"}, "created_at": "2024-02-01T11:00:00Z", "system": false, "type": nil},
		{"id": 12, "body": "cambió la etiqueta a bug", "author": map[string]any{"username": "ana"}, "created_at": "2024-02-01T11:05:00Z", "system": true},
		{"id": 13, "body": "Nota interna", "author": map[string]any{"username": "ana"}, "created_at": "2024-02-01T11:06:00Z", "internal": true},
		{"id": 17, "body": "Nota confidencial", "author": map[string]any{"username": "ana"}, "created_at": "2024-02-01T11:07:00Z", "confidential": true},
		{"id": 14, "body": "Aquí falta un caso", "author": map[string]any{"username": "luis"}, "created_at": "2024-02-01T12:00:00Z", "type": "DiffNote",
			"position": map[string]any{"new_path": "src/a.go", "old_path": "src/a.go", "new_line": 42, "old_line": nil}},
		{"id": 15, "body": "   ", "author": map[string]any{"username": "luis"}, "created_at": "2024-02-01T12:01:00Z"},
		{"id": 16, "body": "Borrada", "author": map[string]any{"username": "luis"}, "created_at": "2024-02-01T12:02:00Z", "type": "DiffNote",
			"position": map[string]any{"new_path": "", "old_path": "src/b.go", "new_line": nil, "old_line": 7}},
	})
	g := f.provider(t, "")
	cs, err := g.Conversation(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 3 {
		t.Fatalf("sin las del sistema, las internas ni las vacías: %+v", cs)
	}
	if cs[0].Kind != CommentIssue || cs[0].ID != 11 || cs[0].Author != "luis" || !strings.HasSuffix(cs[0].URL, "/"+glTestPath+"/-/merge_requests/7#note_11") {
		t.Fatalf("nota general: %+v", cs[0])
	}
	if cs[1].Kind != CommentLine || cs[1].Path != "src/a.go" || cs[1].Line != 42 {
		t.Fatalf("comentario de línea: %+v", cs[1])
	}
	if cs[2].Kind != CommentLine || cs[2].Path != "src/b.go" || cs[2].Line != 7 {
		t.Fatalf("comentario de línea sobre una línea borrada: %+v", cs[2])
	}
}

func TestGitLabRateLimitIsAWait(t *testing.T) {
	f := newGLFake(t)
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	f.routes["/labels"] = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("RateLimit-Remaining", "0")
		w.Header().Set("RateLimit-Reset", strconv.FormatInt(now.Add(40*time.Second).Unix(), 10))
		w.Header().Set("Retry-After", "40")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"message":"Retry later"}`))
	}
	g := f.provider(t, glTestToken)
	g.gl.Now = func() time.Time { return now }
	err := g.Labels(context.Background(), func(Label) error { return nil })
	var we *WaitError
	if !errors.As(err, &we) {
		t.Fatalf("el límite agotado es una espera, no un fallo: %v", err)
	}
	if !we.Until.Equal(now.Add(40 * time.Second)) {
		t.Fatalf("Retry-After manda: %v", we.Until)
	}
	if strings.Contains(we.Error(), glTestToken) {
		t.Fatalf("el mensaje no lleva el token: %s", we.Error())
	}
	// Con el cupo en cero y la hora de reinicio por delante, la siguiente petición ni sale.
	before := g.Requests()
	if err := g.Labels(context.Background(), func(Label) error { return nil }); !errors.As(err, &we) || g.Requests() != before {
		t.Fatalf("no se insiste mientras dure la espera: %v (%d peticiones más)", err, g.Requests()-before)
	}
}

func TestGitLabPermanentFailures(t *testing.T) {
	f := newGLFake(t)
	f.routes[""] = func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") == "tk-invalido-123" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}
	var pe *PermanentError
	_, err := f.provider(t, "").Describe(context.Background())
	if !errors.As(err, &pe) || pe.Code != CodeNotFound {
		t.Fatalf("proyecto que no existe: %v", err)
	}
	_, err = f.provider(t, "tk-invalido-123").Describe(context.Background())
	if !errors.As(err, &pe) || pe.Code != CodeAuth || strings.Contains(err.Error(), "tk-invalido-123") {
		t.Fatalf("token rechazado: %v", err)
	}
}

func TestGitLabKeysetPaginationFollowsOnlyTheQuery(t *testing.T) {
	f := newGLFake(t)
	f.routes["/labels"] = func(w http.ResponseWriter, r *http.Request) {
		// Paginación por cursor: no hay X-Next-Page, y el Link apunta al nombre público del servidor, que aquí no existe.
		if r.URL.Query().Get("cursor") == "" {
			w.Header().Set("Link", `<https://publico.invalid`+glTestRoot+`/labels?cursor=abc&per_page=100&page=1>; rel="next"`)
			glJSON(w, []map[string]any{{"name": "uno", "color": "#111111"}})
			return
		}
		glJSON(w, []map[string]any{{"name": "dos", "color": "#222222"}})
	}
	var names []string
	err := f.provider(t, "").Labels(context.Background(), func(l Label) error { names = append(names, l.Name); return nil })
	if err != nil || len(names) != 2 || names[0] != "uno" || names[1] != "dos" {
		t.Fatalf("etiquetas por cursor: %v, %v", names, err)
	}
}

func TestGitLabOpenAndRepoRef(t *testing.T) {
	g, err := Open("gitlab", "acme/sub/app", "", "")
	if err != nil {
		t.Fatal(err)
	}
	gl := g.(*GitLab)
	if gl.Source() != "gitlab.com/acme/sub/app" || gl.RepoRef() != "acme/sub/app" || gl.ServerURL() != "" || gl.CloneURL() != "https://gitlab.com/acme/sub/app.git" {
		t.Fatalf("gitlab.com: %s %s %q %s", gl.Source(), gl.RepoRef(), gl.ServerURL(), gl.CloneURL())
	}
	if repoText(g) != "acme/sub/app" {
		t.Fatalf("lo que se guarda para reabrir: %q", repoText(g))
	}
	own, err := Open("gitlab", "https://Git.Empresa.com/acme/sub/app.git", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if own.Source() != "git.empresa.com/acme/sub/app" || own.CloneURL() != "https://git.empresa.com/acme/sub/app.git" || own.(*GitLab).ServerURL() != "https://git.empresa.com" {
		t.Fatalf("instalación propia: %s %s", own.Source(), own.CloneURL())
	}
	// Lo guardado en la fila vuelve a abrir el mismo origen (el trabajo lo reabre en cada intento).
	again, err := Open("gitlab", repoText(own), "", "")
	if err != nil || again.Source() != own.Source() || again.CloneURL() != own.CloneURL() {
		t.Fatalf("reabrir %q: %v", repoText(own), err)
	}
	for _, bad := range []string{"solo", "acme/../x", "ftp://git.empresa.com/a/b", "http://git.empresa.com/a/b", "https://u:p@git.empresa.com/a/b", "https://git.empresa.com/a/b?x=1"} {
		_, err := Open("gitlab", bad, "", "")
		var pe *PermanentError
		if !errors.As(err, &pe) || pe.Code != CodeInvalid {
			t.Errorf("«%s» no es un proyecto de GitLab válido: %v", bad, err)
		}
	}
}

func TestGitLabServerQualifier(t *testing.T) {
	if !AcceptsServer("gitlab") || AcceptsServer("github") {
		t.Fatal("GitLab admite un servidor propio y GitHub no")
	}
	q := qualifiers["gitlab"]
	for server, want := range map[string]string{
		"https://git.empresa.com":  "https://git.empresa.com/acme/app",
		"git.empresa.com":          "https://git.empresa.com/acme/app",
		"https://git.empresa.com/": "https://git.empresa.com/acme/app",
		"https://gitlab.com":       "acme/app",
		// Bajo una subruta: «//» dice dónde acaba el servidor.
		"https://git.empresa.com/gl/": "https://git.empresa.com/gl//acme/app",
	} {
		got, err := q(server, "acme/app")
		if err != nil || got != want {
			t.Errorf("servidor «%s»: %q, %v (quería %q)", server, got, err, want)
		}
	}
	for _, bad := range []string{"http://git.empresa.com", "ftp://git.empresa.com", "https://u:p@git.empresa.com", "https://git.empresa.com/?x=1", "https://git.empresa.com/a/../b"} {
		if _, err := q(bad, "acme/app"); err == nil {
			t.Errorf("«%s» no debería aceptarse como servidor", bad)
		}
	}
	// Una dirección completa en el campo del repositorio manda sobre el servidor.
	if got, err := q("https://otro.example", "https://git.empresa.com/acme/app"); err != nil || got != "https://git.empresa.com/acme/app" {
		t.Errorf("dirección completa: %q, %v", got, err)
	}
}

func TestCheckServerAppliesTheAddressPolicy(t *testing.T) {
	ctx := context.Background()
	lookup := func(ips ...string) func(context.Context, string) ([]net.IP, error) {
		return func(context.Context, string) ([]net.IP, error) {
			var out []net.IP
			for _, s := range ips {
				out = append(out, net.ParseIP(s))
			}
			return out, nil
		}
	}
	open := func(repo string) Provider {
		t.Helper()
		p, err := Open("gitlab", repo, "", "")
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	// gitlab.com es el servicio público: ni se resuelve (aquí fallaría si se mirara).
	s := &Service{Policy: onboarding.Policy{Lookup: func(context.Context, string) ([]net.IP, error) { return nil, errors.New("sin red") }}}
	if err := s.checkServer(ctx, open("acme/app")); err != nil {
		t.Fatalf("gitlab.com no se comprueba: %v", err)
	}
	// Una instalación propia con dirección pública pasa; una que resuelve a la red interna, no.
	s = &Service{Policy: onboarding.Policy{Lookup: lookup("203.0.113.7")}}
	if err := s.checkServer(ctx, open("https://git.empresa.com/acme/app")); err != nil {
		t.Fatalf("servidor público: %v", err)
	}
	for _, ip := range []string{"10.0.0.5", "127.0.0.1", "169.254.169.254", "192.168.1.9", "::1"} {
		s = &Service{Policy: onboarding.Policy{Lookup: lookup(ip)}}
		for _, repo := range []string{"https://git.empresa.com/acme/app", "https://git.empresa.com/gl//acme/app"} {
			if err := s.checkServer(ctx, open(repo)); err == nil {
				t.Errorf("un servidor que resuelve a %s no debería aceptarse (%s)", ip, repo)
			}
		}
	}
	// Una dirección interna escrita tal cual tampoco.
	s = &Service{}
	if err := s.checkServer(ctx, open("https://10.1.2.3/acme/app")); err == nil {
		t.Error("una IP interna no se acepta por omisión")
	}
	// El administrador puede abrirlo: la misma política de las importaciones.
	s = &Service{Policy: onboarding.Policy{AllowPrivate: true}}
	if err := s.checkServer(ctx, open("https://10.1.2.3/acme/app")); err != nil {
		t.Errorf("con JIGHUB_IMPORT_ALLOW_PRIVATE se acepta: %v", err)
	}
	// http solo con la política de pruebas.
	s = &Service{Policy: onboarding.Policy{AllowHTTP: true, AllowPrivate: true}}
	if err := s.checkServer(ctx, open("http://127.0.0.1:9/acme/app")); err != nil {
		t.Errorf("http local con la política abierta: %v", err)
	}
	s = &Service{Policy: onboarding.Policy{AllowPrivate: true}}
	if err := s.checkServer(ctx, open("http://127.0.0.1:9/acme/app")); err == nil {
		t.Error("http se rechaza sin AllowHTTP")
	}
}

func TestGitHubHasNoCustomServer(t *testing.T) {
	g, err := Open("github", "octo/app", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := g.(CustomServer); ok {
		t.Fatal("GitHub no tiene servidor propio")
	}
	if err := (&Service{}).checkServer(context.Background(), g); err != nil {
		t.Fatalf("GitHub no pasa por la política de servidores: %v", err)
	}
}

func TestOriginVocabulary(t *testing.T) {
	if PullWord("gitlab") != "merge request" || PullWord("github") != "pull request" {
		t.Fatal("vocabulario de lo que se une")
	}
	if PieceTitleFor("gitlab", PiecePulls) != "Merge requests" || PieceTitleFor("github", PiecePulls) != PieceTitle(PiecePulls) || PieceTitleFor("gitlab", PieceLabels) != "Etiquetas" {
		t.Fatal("títulos de las piezas por origen")
	}
	if capital("merge request") != "Merge request" || capital("") != "" {
		t.Fatal("capital")
	}
}

func TestGitLabIsRegistered(t *testing.T) {
	found := false
	for _, n := range Providers() {
		found = found || n == "gitlab"
	}
	if !found {
		t.Fatal("el origen gitlab no está registrado")
	}
}

// El servidor de una instalación propia se comprueba al conectar, no solo al empezar (DNS rebinding).
func TestCustomGitLabServerIsCheckedAtConnect(t *testing.T) {
	f := newGLFake(t)
	for allow, blocked := range map[bool]bool{false: true, true: false} {
		s := &Service{Policy: onboarding.Policy{AllowPrivate: allow}}
		p, err := s.openProvider("gitlab", f.srv.URL+"/"+glTestPath, "glpat-x")
		if err != nil {
			t.Fatal(err)
		}
		resp, err := p.(*GitLab).gl.HTTP.Get(f.srv.URL)
		if err == nil {
			resp.Body.Close()
		}
		if errors.Is(err, netguard.ErrBlocked) != blocked {
			t.Errorf("AllowPrivate=%v: %v", allow, err)
		}
	}
}

func TestGitLabApprovalsComeFromSystemNotes(t *testing.T) {
	f := newGLFake(t)
	note := func(id int, who, body, at string) map[string]any {
		return map[string]any{"id": id, "body": body, "author": map[string]any{"username": who}, "created_at": at, "system": true}
	}
	f.routes["/merge_requests/7/notes"] = glPaged(10, []map[string]any{
		note(1, "ana", "approved this merge request", "2024-02-01T11:00:00Z"),
		note(2, "luis", "approved this merge request", "2024-02-01T11:01:00Z"),
		note(3, "luis", "unapproved this merge request", "2024-02-01T11:02:00Z"),
	})
	cs, err := f.provider(t, glTestToken).Conversation(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 1 || cs[0].Kind != CommentReview || cs[0].Author != "ana" || cs[0].Verdict != "approved" || cs[0].Body == "" {
		t.Fatalf("aprobaciones: %+v", cs)
	}
}
