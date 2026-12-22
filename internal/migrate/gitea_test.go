package migrate_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/migrate"
	"jighub/internal/onboarding"
	"jighub/internal/store"
)

// Pruebas del origen Gitea y Forgejo contra un servidor falso con la forma de la API v1. Necesitan PostgreSQL, como las demás.

const (
	gtServer = "https://git.ejemplo.test"
	gtToken  = "token-de-gitea-de-prueba"
)

type fakeGitea struct {
	mu    sync.Mutex
	srv   *httptest.Server
	auths []string
	uris  []string
	// account son los repositorios de la organización «acme»; anonDenied, los que no se leen sin token.
	account    []map[string]any
	anonDenied map[string]bool
}

func gtRepoObj(name, owner string, private bool) map[string]any {
	return map[string]any{"full_name": "acme/" + name, "private": private, "size": 4, "owner": map[string]any{"visibility": owner}}
}

func newFakeGitea(t *testing.T) *fakeGitea {
	t.Helper()
	f := &fakeGitea{anonDenied: map[string]bool{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

// page entrega de dos en dos, con la cabecera Link y el total como Gitea.
func (f *fakeGitea) page(w http.ResponseWriter, r *http.Request, all []map[string]any) {
	const per = 2
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	page = max(page, 1)
	from, to := min((page-1)*per, len(all)), min(page*per, len(all))
	last := max((len(all)+per-1)/per, 1)
	if last > 1 {
		link := fmt.Sprintf(`<https://otro.invalid/x?page=%d>; rel="last"`, last)
		if page < last {
			link = fmt.Sprintf(`<https://otro.invalid/x?page=%d>; rel="next",`, page+1) + link
		}
		w.Header().Set("Link", link)
	}
	w.Header().Set("X-Total-Count", strconv.Itoa(len(all)))
	_ = json.NewEncoder(w).Encode(append([]map[string]any{}, all[from:to]...))
}

func (f *fakeGitea) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.auths = append(f.auths, r.Header.Get("Authorization"))
	f.uris = append(f.uris, r.URL.RequestURI())
	w.Header().Set("Content-Type", "application/json")
	user := func(login string) map[string]any { return map[string]any{"login": login} }
	issue := func(n int, comments int) map[string]any {
		return map[string]any{"number": n, "state": "open", "title": "Issue " + strconv.Itoa(n), "body": "texto de @ana", "user": user("ana"),
			"comments": comments, "created_at": ts(n, 10), "updated_at": ts(n, 11), "labels": []any{map[string]any{"name": "error", "color": "00aabb"}}}
	}
	if r.URL.Path == "/orgs/acme/repos" {
		f.page(w, r, f.account)
		return
	}
	for _, repo := range f.account {
		if path := "/repos/" + repo["full_name"].(string); r.URL.Path == path {
			if r.Header.Get("Authorization") == "" && f.anonDenied[repo["full_name"].(string)] {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_ = json.NewEncoder(w).Encode(repo)
			return
		}
	}
	switch r.URL.Path {
	case "/attachments/aaa-1":
		_, _ = w.Write([]byte("hola"))
		return
	case "/attachments/aaa-3": // manda menos de lo que declara
		_, _ = w.Write([]byte("co"))
		return
	case "/attachments/aaa-4": // a otro almacén
		http.Redirect(w, r, "https://almacen.invalid/x", http.StatusFound)
		return
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/repos/acme/app")
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	switch rest {
	case "":
		_ = json.NewEncoder(w).Encode(map[string]any{"full_name": "acme/app", "private": true, "has_issues": true, "has_pull_requests": true,
			"has_releases": true, "owner": map[string]any{"visibility": "public"}})
	case "/labels":
		f.page(w, r, []map[string]any{{"name": "error", "color": "00aabb"}, {"name": "idea", "color": "112233"}, {"name": "duda", "color": "445566"}})
	case "/milestones":
		f.page(w, r, []map[string]any{{"title": "1.0", "state": "open"}})
	case "/tags":
		f.page(w, r, []map[string]any{{"name": "v1.0.0", "commit": map[string]any{"sha": shaPull1}}})
	case "/releases":
		f.page(w, r, []map[string]any{{"tag_name": "v1.0.0", "name": "Primera", "body": "notas", "target_commitish": "main", "created_at": ts(5, 1),
			"published_at": ts(5, 2), "author": user("ana"), "assets": []any{
				map[string]any{"uuid": "aaa-1", "name": "../app.bin", "size": 4, "browser_download_url": "https://otro.invalid/robar"},
				map[string]any{"uuid": "aaa-2", "name": "fuera.zip", "size": 0, "type": "external", "browser_download_url": "https://otro.invalid/y"},
				map[string]any{"uuid": "aaa-3", "name": "corto.bin", "size": 10},
				map[string]any{"uuid": "aaa-4", "name": "lejos.bin", "size": 3},
				map[string]any{"uuid": "aaa-5", "name": "enorme.bin", "size": 1 << 40},
			}}})
	case "/issues": // del más nuevo al más antiguo, como Gitea
		f.page(w, r, []map[string]any{issue(5, 0), issue(4, 0), issue(2, 1)})
	case "/issues/2/comments":
		_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 7, "body": "un comentario", "user": user("beto"), "created_at": ts(3, 1)}})
	case "/pulls":
		f.page(w, r, []map[string]any{
			{"number": 1, "state": "closed", "title": "Unido", "user": user("ana"), "merged": true, "merge_commit_sha": shaPull1,
				"merged_at": ts(6, 1), "closed_at": ts(6, 1), "created_at": ts(5, 1), "updated_at": ts(6, 1)},
			{"number": 3, "state": "closed", "title": "Descartado", "user": user("beto"), "merged": false, "merge_commit_sha": nil,
				"closed_at": ts(6, 2), "created_at": ts(5, 2), "updated_at": ts(6, 2)},
		})
	case "/issues/1/comments", "/issues/3/comments":
		_, _ = w.Write([]byte(`[]`))
	case "/pulls/1/reviews":
		f.page(w, r, []map[string]any{
			{"id": 11, "state": "APPROVED", "body": "bien", "user": user("beto"), "comments_count": 1, "submitted_at": ts(5, 3)},
			{"id": 12, "state": "PENDING", "body": "borrador que nadie más ve", "user": user("ana"), "comments_count": 1, "submitted_at": ts(5, 4)},
		})
	case "/pulls/1/reviews/11/comments":
		_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 21, "body": "en esta línea", "path": "main.go", "position": 3, "user": user("beto"), "created_at": ts(5, 3)}})
	case "/pulls/3/reviews":
		_, _ = w.Write([]byte(`[]`))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// publicDNS hace que las direcciones de prueba resuelvan a una máquina pública: la política de direcciones se aplica igual.
func publicDNS(ip string) onboarding.Policy {
	return onboarding.Policy{Lookup: func(context.Context, string) ([]net.IP, error) { return []net.IP{net.ParseIP(ip)}, nil }}
}

func giteaEnv(t *testing.T) (*env, *fakeGitea) {
	e := newEnv(t)
	f := newFakeGitea(t)
	e.svc.Bases["gitea"] = f.srv.URL
	e.svc.Policy = publicDNS("203.0.113.7")
	// Publicar una versión y adjuntarle archivos miran los nombres protegidos.
	return e, f
}

func TestGiteaMigratesIntoAProject(t *testing.T) {
	e, f := giteaEnv(t)
	req := e.existing()
	req.Provider, req.Repo, req.Token = "gitea", gtServer+"/acme/app", gtToken
	m := e.start(req)
	if m.Source != "git.ejemplo.test/acme/app" || m.Repo != gtServer+"/acme/app" {
		t.Fatalf("origen: %q %q", m.Source, m.Repo)
	}
	e.run(m.ID)
	if got := e.get(m.ID); got.State != migrate.StDone || got.TokenSealed != nil {
		t.Fatalf("migración: %s %s", got.State, got.Error)
	}
	// Del más antiguo al más nuevo, aunque Gitea los dé al revés.
	number := func(n int32) int32 {
		row, err := e.q.GetIssueImport(e.ctx, store.GetIssueImportParams{ProjectID: e.proj.ID, Source: "git.ejemplo.test/acme/app", SourceNumber: n})
		if err != nil {
			t.Fatalf("issue %d: %v", n, err)
		}
		return row.IssueNumber
	}
	if !(number(2) < number(4) && number(4) < number(5)) {
		t.Errorf("orden de los issues: %d %d %d", number(2), number(4), number(5))
	}
	if s := e.step(m.ID, migrate.PieceLabels); s.Total != 3 {
		t.Errorf("etiquetas: %+v", s)
	}
	if s := e.step(m.ID, migrate.PieceReleases); s.Created != 1 {
		t.Errorf("versiones: %+v %v", s, e.notes(m.ID))
	}
	if s := e.step(m.ID, migrate.PiecePulls); s.Total != 2 || s.Created != 2 {
		t.Errorf("pull requests: %+v %v", s, e.notes(m.ID))
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range f.auths {
		if a != "token "+gtToken {
			t.Fatalf("cabecera: %q", a)
		}
	}
	for _, u := range f.uris {
		if strings.Contains(u, gtToken) {
			t.Error("el token viajó en la dirección: " + u)
		}
		if strings.Contains(u, "/reviews/12/") {
			t.Error("se leyó un borrador de reseña")
		}
	}
}

func TestGiteaBringsReleaseFiles(t *testing.T) {
	e, f := giteaEnv(t)
	req := e.existing(migrate.PieceReleases)
	req.Provider, req.Repo, req.Token = "gitea", gtServer+"/acme/app", gtToken
	for range 2 { // repetirla no duplica
		m := e.start(req)
		e.run(m.ID)
		if got := e.get(m.ID); got.State != migrate.StDone {
			t.Fatalf("migración: %s %s", got.State, got.Error)
		}
		rel, err := e.svc.Releases.Get(e.ctx, e.proj.ID, "v1.0.0")
		if err != nil {
			t.Fatal(err)
		}
		files, err := e.svc.Releases.Attachments(e.ctx, rel.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(files) != 1 || files[0].Name != "app.bin" || files[0].Size != 4 {
			t.Fatalf("adjuntos: %+v %v", files, e.notes(m.ID))
		}
		if s := e.step(m.ID, migrate.PieceReleases); !strings.Contains(s.Detail, "4 adjuntos sin traer") {
			t.Errorf("resumen: %q %v", s.Detail, e.notes(m.ID))
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, u := range f.uris {
		if strings.Contains(u, "/robar") || strings.Contains(u, gtToken) {
			t.Error("dirección: " + u)
		}
	}
}

func TestGiteaAccountVisibilityNeverRises(t *testing.T) {
	e, f := giteaEnv(t)
	e.svc.EnqueueAccount = func(context.Context, pgx.Tx, uuid.UUID) error { return nil }
	f.account = []map[string]any{gtRepoObj("abierto", "public", false), gtRepoObj("entrar", "public", false), gtRepoObj("secreto", "public", true),
		gtRepoObj("oculto", "private", false)}
	f.anonDenied["acme/entrar"] = true // la instalación exige entrar para verlo
	b, err := e.svc.ListAccount(e.ctx, e.caller(e.admin), migrate.AccountRequest{Provider: "gitea", Account: gtServer + "/acme", Token: gtToken, Org: e.org})
	if err != nil {
		t.Fatal(err)
	}
	if b.Server != gtServer || b.Account != "acme" {
		t.Fatalf("tanda: %q %q", b.Server, b.Account)
	}
	paths := []string{"acme/abierto", "acme/entrar", "acme/secreto", "acme/oculto"}
	e.startAccount(e.admin, b, e.choice(b, authz.VisPublic, paths...))
	for _, p := range paths {
		e.advance(b)
		e.finishChild(b, p)
	}
	e.advance(b)
	var got []string
	for _, in := range e.code.started {
		got = append(got, in.Name+"="+in.Visibility)
	}
	if strings.Join(got, " ") != "abierto=public entrar=private secreto=private oculto=private" {
		t.Errorf("visibilidades: %v", got)
	}
}

func TestGiteaServerInTheInternalNetworkIsRefused(t *testing.T) {
	e := newEnv(t)
	e.svc.Policy = publicDNS("10.0.0.5")
	_, err := e.svc.ListAccount(e.ctx, e.caller(e.admin), migrate.AccountRequest{Provider: "gitea", Account: gtServer + "/acme", Token: gtToken, Org: e.org})
	wantKind(t, err, accounts.KindInvalid)
	req := e.existing()
	req.Provider, req.Repo = "gitea", gtServer+"/acme/app"
	_, err = e.svc.Start(e.ctx, e.caller(e.admin), req)
	if err == nil {
		t.Fatal("un servidor de la red interna no se admite")
	}
}
