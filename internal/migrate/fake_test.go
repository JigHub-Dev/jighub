package migrate_test

import (
	"context"
	"encoding/json"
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

	"jighub/internal/jigd"
)

// fakeGitHub imita la parte de la API REST de GitHub que usa la migración: el repositorio acme/app, con paginación por la cabecera
// Link, las cabeceras X-RateLimit-* y un 403 de límite agotado cuando se gasta el presupuesto de peticiones.
type fakeGitHub struct {
	mu      sync.Mutex
	srv     *httptest.Server
	perPage int       // elementos por página, sin importar lo que pida el cliente: obliga a seguir el Link
	budget  int       // peticiones que atiende antes de agotar el límite; 0 = sin límite
	served  int       // peticiones atendidas (la búsqueda tiene su cupo aparte y no cuenta)
	reset   time.Time // cuándo se libera el límite
	token   string    // si no está vacío, exige «Authorization: Bearer <token>»
	auths   []string
	paths   []string
	hook    func(path string) // se llama con cada petición, para cambiar algo a mitad

	labels, milestones, tags, releases, pulls, issues []map[string]any
	commits                                           []map[string]any // /commits; nil: 404
	branches                                          []map[string]any // /branches; con ellas, la principal es «main»
	open                                              []map[string]any // los pull requests abiertos
	api                                               map[string]any   // respuestas sueltas por ruta del repositorio
	repoLists                                         bool             // sirve las listas de comentarios de todo el repositorio
	comments, reviews, lineComments                   map[int][]map[string]any

	visibility string           // la del repositorio; vacío no la dice (cuenta como privado)
	graphql    http.HandlerFunc // /graphql (discusiones_test.go)
}

func newFakeGitHub(t *testing.T) *fakeGitHub {
	t.Helper()
	f := &fakeGitHub{perPage: 2, reset: time.Now().Add(37 * time.Minute).Truncate(time.Second),
		comments: map[int][]map[string]any{}, reviews: map[int][]map[string]any{}, lineComments: map[int][]map[string]any{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeGitHub) url() string { return f.srv.URL }

// setBudget cambia cuántas peticiones más atiende antes de agotar el límite (0 = sin límite).
func (f *fakeGitHub) setBudget(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.served = 0
	f.budget = n
}

func (f *fakeGitHub) requested() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.paths...)
}

func (f *fakeGitHub) authHeaders() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.auths...)
}

func (f *fakeGitHub) countPaths(prefix string) int {
	n := 0
	for _, p := range f.requested() {
		if strings.HasPrefix(p, prefix) {
			n++
		}
	}
	return n
}

func (f *fakeGitHub) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.auths = append(f.auths, r.Header.Get("Authorization"))
	f.paths = append(f.paths, r.URL.RequestURI())
	if f.hook != nil {
		f.hook(r.URL.Path)
	}
	search := strings.HasPrefix(r.URL.Path, "/search/")
	if !search {
		f.served++
		if f.budget > 0 && f.served > f.budget {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(f.reset.Unix(), 10))
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
			return
		}
		rem := 4999
		if f.budget > 0 {
			rem = f.budget - f.served
		}
		w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(rem))
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(f.reset.Unix(), 10))
	}
	if f.token != "" && r.Header.Get("Authorization") != "Bearer "+f.token {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"Bad credentials"}`))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	const base = "/repos/acme/app"
	rest := strings.TrimPrefix(r.URL.Path, base)
	switch {
	case r.URL.Path == "/graphql" && f.graphql != nil:
		f.graphql(w, r)
	case r.URL.Path == "/repos/acme/privado":
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"Not Found"}`))
	case r.URL.Path == "/search/issues":
		n := 0
		for _, i := range f.issues {
			if i["pull_request"] == nil {
				n++
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"total_count": n})
	case !strings.HasPrefix(r.URL.Path, base):
		w.WriteHeader(http.StatusNotFound)
	case rest == "":
		repo := map[string]any{"full_name": "acme/app", "html_url": "https://github.com/acme/app", "private": false, "visibility": f.visibility}
		if f.branches != nil {
			repo["default_branch"] = "main"
		}
		_ = json.NewEncoder(w).Encode(repo)
	case rest == "/branches" && f.branches != nil:
		f.page(w, r, f.branches)
	case rest == "/labels":
		f.page(w, r, f.labels)
	case rest == "/milestones":
		f.page(w, r, f.milestones)
	case rest == "/commits" && f.commits != nil:
		f.page(w, r, f.commits)
	case rest == "/issues/comments" && f.repoLists:
		f.page(w, r, repoList(f.comments, "issue_url", "issues"))
	case rest == "/pulls/comments" && f.repoLists:
		f.page(w, r, repoList(f.lineComments, "pull_request_url", "pulls"))
	case rest == "/tags":
		f.page(w, r, f.tags)
	case rest == "/releases":
		f.page(w, r, f.releases)
	case f.api[rest] != nil:
		_ = json.NewEncoder(w).Encode(f.api[rest])
	case rest == "/pulls" && r.URL.Query().Get("state") == "open":
		f.page(w, r, f.open)
	case rest == "/pulls":
		f.page(w, r, f.pulls)
	case rest == "/issues":
		state := r.URL.Query().Get("state")
		var out []map[string]any
		for _, i := range f.issues {
			if state == "all" || i["state"] == state {
				out = append(out, i)
			}
		}
		f.page(w, r, out)
	case strings.HasPrefix(rest, "/issues/") && strings.HasSuffix(rest, "/comments"):
		f.page(w, r, f.comments[numberIn(rest)])
	case strings.HasPrefix(rest, "/pulls/") && strings.HasSuffix(rest, "/reviews"):
		f.page(w, r, f.reviews[numberIn(rest)])
	case strings.HasPrefix(rest, "/pulls/") && strings.HasSuffix(rest, "/comments"):
		f.page(w, r, f.lineComments[numberIn(rest)])
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// repoList junta los comentarios de todos los hilos, diciendo de cuál es cada uno, como las listas del repositorio.
func repoList(threads map[int][]map[string]any, key, kind string) []map[string]any {
	var out []map[string]any
	for _, n := range slices.Sorted(maps.Keys(threads)) {
		for _, c := range threads[n] {
			x := maps.Clone(c)
			x[key] = fmt.Sprintf("https://api.github.com/repos/acme/app/%s/%d", kind, n)
			out = append(out, x)
		}
	}
	return out
}

// numberIn saca N de «/issues/N/comments» o «/pulls/N/reviews».
func numberIn(rest string) int {
	n, _ := strconv.Atoi(strings.Split(rest, "/")[2])
	return n
}

// page entrega una página de la lista y, si quedan más, la cabecera Link con rel="next".
func (f *fakeGitHub) page(w http.ResponseWriter, r *http.Request, all []map[string]any) {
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
		q := r.URL.Query()
		q.Set("page", strconv.Itoa(page+1))
		w.Header().Set("Link", fmt.Sprintf(`<%s%s?%s>; rel="next", <%s%s?page=99>; rel="last"`, f.srv.URL, r.URL.Path, q.Encode(), f.srv.URL, r.URL.Path))
	}
	out := all[from:to]
	if out == nil {
		out = []map[string]any{}
	}
	_ = json.NewEncoder(w).Encode(out)
}

// ---- datos de ejemplo ----

// Los SHA de los pull requests y de las versiones, de 40 cifras hexadecimales.
const (
	shaPull1    = "1111111111111111111111111111111111111111" // PR #1, unido: está en el espejo como @5
	shaPull3    = "3333333333333333333333333333333333333333" // PR #3, unido: el espejo no lo conoce
	shaPull2    = "2222222222222222222222222222222222222222" // PR #2, cerrado sin unir: GitHub trae un SHA de prueba, que no vale
	shaRelOne   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" // versión V1.0.0
	shaRelOld   = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" // versión v0.9
	timeBase    = "2024-03-01T10:00:00Z"
	timeUpdated = "2024-03-10T10:00:00Z"
)

func ts(day int, hour int) string {
	return time.Date(2024, 3, day, hour, 0, 0, 0, time.UTC).Format(time.RFC3339)
}

func ghUserObj(login string) map[string]any { return map[string]any{"login": login} }

func ghIssueObj(n int, state, title, body string, comments int, updated string, pull bool) map[string]any {
	i := map[string]any{
		"number": n, "title": title, "body": body, "state": state, "state_reason": nil,
		"html_url": fmt.Sprintf("https://github.com/acme/app/issues/%d", n), "user": ghUserObj("octo-cat"),
		"labels": []any{}, "milestone": nil, "assignees": []any{}, "comments": comments,
		"created_at": timeBase, "updated_at": updated, "closed_at": nil, "closed_by": nil,
	}
	if state == "closed" {
		i["closed_at"] = updated
		i["closed_by"] = ghUserObj("maint")
	}
	if pull {
		i["pull_request"] = map[string]any{"url": fmt.Sprintf("https://api.github.com/repos/acme/app/pulls/%d", n)}
	}
	return i
}

func ghPullObj(n int, title, body, mergeSHA, mergedAt, updated string) map[string]any {
	p := map[string]any{
		"number": n, "title": title, "body": body, "html_url": fmt.Sprintf("https://github.com/acme/app/pull/%d", n), "user": ghUserObj("octo-cat"),
		"merge_commit_sha": mergeSHA, "merged_at": nil, "closed_at": updated, "created_at": timeBase, "updated_at": updated,
		"labels": []any{}, "milestone": nil, "head": map[string]any{"ref": "feature-" + strconv.Itoa(n)}, "base": map[string]any{"ref": "main"},
	}
	if mergedAt != "" {
		p["merged_at"] = mergedAt
	}
	return p
}

// seed carga el repositorio de ejemplo:
//
//	etiquetas      bug, «Área: web» (con descripción), documentación
//	hitos          v1.0 (abierto, con fecha), v0.9 (cerrado)
//	versiones      V1.0.0 (nombre que jig normaliza), v0.9 (su commit no está en el tronco), borrador, sin-tag (GitHub no dijo su commit)
//	issues         #4 abierto, #5 cerrado; #1, #2 y #3 son los pull requests, que GitHub mezcla con los issues
//	pull requests  #1 unido (@5 en el espejo), #2 cerrado sin unir, #3 unido con un commit que el espejo no conoce
func (f *fakeGitHub) seed() {
	f.labels = []map[string]any{
		{"name": "bug", "color": "d73a4a", "description": "Algo falla"},
		{"name": "Área: web", "color": "#0E8A16", "description": "Todo lo de la web"},
		{"name": "documentación", "color": "no-es-un-color", "description": ""},
	}
	due := "2024-06-30T00:00:00Z"
	f.milestones = []map[string]any{
		{"title": "v0.9", "description": "Beta", "state": "closed", "due_on": nil, "created_at": "2023-02-03T04:05:06Z", "closed_at": "2023-05-06T07:08:09Z"},
		{"title": "v1.0", "description": "Primera estable", "state": "open", "due_on": due},
	}
	f.tags = []map[string]any{
		{"name": "V1.0.0", "commit": map[string]any{"sha": shaRelOne}},
		{"name": "v0.9", "commit": map[string]any{"sha": shaRelOld}},
	}
	// GitHub entrega las versiones de la más nueva a la más antigua.
	f.releases = []map[string]any{
		{"tag_name": "V1.0.0", "name": "Primera estable", "body": "Notas: mira #7 y @ana", "html_url": "https://github.com/acme/app/releases/tag/V1.0.0",
			"draft": false, "prerelease": false, "created_at": ts(20, 9), "published_at": ts(20, 10), "author": ghUserObj("maint")},
		{"tag_name": "v1.1.0-rc1", "name": "Borrador", "body": "Sin terminar", "html_url": "", "draft": true, "prerelease": true, "created_at": ts(15, 9), "published_at": nil, "author": ghUserObj("maint")},
		{"tag_name": "sin-tag", "name": "Sin commit", "body": "", "html_url": "", "draft": false, "prerelease": false, "created_at": ts(12, 9), "published_at": ts(12, 10), "author": nil},
		{"tag_name": "v0.9", "name": "Beta", "body": "La beta", "html_url": "https://github.com/acme/app/releases/tag/v0.9",
			"draft": false, "prerelease": true, "created_at": ts(2, 9), "published_at": ts(2, 10), "author": ghUserObj("maint")},
	}
	p1 := ghPullObj(1, "Agrega el login", "Cierra #4, gracias @ana", shaPull1, ts(5, 12), ts(6, 12))
	p1["labels"] = []any{map[string]any{"name": "bug", "color": "d73a4a", "description": "Algo falla"}}
	p1["milestone"] = map[string]any{"title": "v1.0"}
	p2 := ghPullObj(2, "Prueba descartada", "", shaPull2, "", ts(7, 12))
	p3 := ghPullObj(3, "Arregla la fecha", "Cuerpo del tres", shaPull3, ts(8, 12), ts(9, 12))
	f.pulls = []map[string]any{p1, p2, p3}
	f.issues = []map[string]any{
		ghIssueObj(1, "closed", "Agrega el login", "", 1, ts(6, 12), true),
		ghIssueObj(2, "closed", "Prueba descartada", "", 0, ts(7, 12), true),
		ghIssueObj(3, "closed", "Arregla la fecha", "", 0, ts(9, 12), true),
		ghIssueObj(4, "open", "Falla el login", "Pasa con #1", 1, timeUpdated, false),
		ghIssueObj(5, "closed", "Ya resuelto", "Era un detalle", 0, timeUpdated, false),
	}
	f.comments[1] = []map[string]any{
		{"id": 101, "body": "Se ve bien, pero revisa #4", "html_url": "https://github.com/acme/app/pull/1#issuecomment-101", "user": ghUserObj("revisora"), "created_at": ts(5, 13)},
	}
	f.comments[4] = []map[string]any{
		{"id": 401, "body": "Yo también lo veo", "html_url": "https://github.com/acme/app/issues/4#issuecomment-401", "user": ghUserObj("otra"), "created_at": ts(6, 9)},
	}
	f.reviews[1] = []map[string]any{
		{"id": 201, "body": "", "state": "COMMENTED", "user": ghUserObj("revisora"), "submitted_at": ts(5, 11)}, // sin texto ni veredicto: no se guarda
		{"id": 202, "body": "Pido un cambio en el nombre", "state": "CHANGES_REQUESTED", "html_url": "https://github.com/acme/app/pull/1#pullrequestreview-202", "user": ghUserObj("revisora"), "submitted_at": ts(5, 14)},
	}
	f.lineComments[1] = []map[string]any{
		{"id": 301, "body": "Mejor `hash`", "path": "auth/login.go", "line": 0, "original_line": 12, "html_url": "https://github.com/acme/app/pull/1#discussion_r301", "user": ghUserObj("revisora"), "created_at": ts(5, 15)},
	}
}

// ---- espejo de jigd ----

// fakeMirror es el espejo git de jigd: dice qué SHA corresponde a cada @N. Los @N sin SHA son los que el espejo no había exportado.
type fakeMirror struct {
	mu     sync.Mutex
	tip    uint64
	shas   map[uint64]string
	ranges [][2]uint64
	ops    []string
	args   []map[string]any
	scan   string // el campo `scan` de project_info: las reglas [scan] del proyecto
}

func (m *fakeMirror) ProjectInfo(_ context.Context, project string) (jigd.Info, error) {
	return jigd.Info{Project: project, Tip: m.tip, Scan: []byte(m.scan)}, nil
}

func (m *fakeMirror) GitCommits(_ context.Context, _ string, from, to uint64) ([]jigd.GitCommit, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ranges = append(m.ranges, [2]uint64{from, to})
	var out []jigd.GitCommit
	for tx := from; tx <= to && tx <= m.tip; tx++ {
		e := jigd.GitCommit{Tx: tx}
		if sha, ok := m.shas[tx]; ok {
			s := sha
			e.Commit, e.Exported = &s, true
		}
		out = append(out, e)
	}
	return out, nil
}

func (m *fakeMirror) Call(_ context.Context, op string, args map[string]any, _ any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ops = append(m.ops, op)
	m.args = append(m.args, args)
	return nil
}
