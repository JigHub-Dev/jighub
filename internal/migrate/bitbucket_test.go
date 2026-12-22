package migrate_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/migrate"
)

// Pruebas del origen Bitbucket Cloud contra un servidor falso con la forma de la API 2.0. Necesitan PostgreSQL, como las demás.

const bbToken = "token-de-bitbucket-de-prueba"

type fakeBitbucket struct {
	mu    sync.Mutex
	srv   *httptest.Server
	auths []string
	uris  []string
	// account son los repositorios del workspace «acme».
	account []map[string]any
}

func newFakeBitbucket(t *testing.T) *fakeBitbucket {
	t.Helper()
	f := &fakeBitbucket{}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

// page entrega de uno en uno, con `next` como Bitbucket.
func (f *fakeBitbucket) page(w http.ResponseWriter, r *http.Request, all []map[string]any) {
	i := 0
	if r.URL.Query().Get("page") == "2" {
		i = 1
	}
	out := map[string]any{"values": []map[string]any{}}
	if i < len(all) {
		if i == 0 && len(all) > 1 {
			out["values"] = all[:1]
			q := r.URL.Query()
			q.Set("page", "2")
			out["next"] = f.srv.URL + r.URL.Path + "?" + q.Encode()
		} else {
			out["values"] = all[i:]
		}
	}
	_ = json.NewEncoder(w).Encode(out)
}

func (f *fakeBitbucket) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.auths = append(f.auths, r.Header.Get("Authorization"))
	f.uris = append(f.uris, r.URL.RequestURI())
	w.Header().Set("Content-Type", "application/json")
	user := func(name string) map[string]any { return map[string]any{"nickname": name, "display_name": name} }
	if r.URL.Path == "/repositories/acme" {
		f.page(w, r, f.account)
		return
	}
	for _, repo := range f.account {
		if r.URL.Path == "/repositories/"+repo["full_name"].(string) {
			_ = json.NewEncoder(w).Encode(repo)
			return
		}
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/repositories/acme/app")
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	switch rest {
	case "":
		_ = json.NewEncoder(w).Encode(map[string]any{"full_name": "acme/app", "is_private": true, "has_issues": false})
	case "/pullrequests":
		f.page(w, r, []map[string]any{
			{"id": 1, "state": "MERGED", "title": "Unido", "summary": map[string]any{"raw": "cierra #4, gracias @ana"}, "author": user("ana"),
				"merge_commit": map[string]any{"hash": shaPull1[:12]}, "created_on": ts(5, 1), "updated_on": ts(6, 1), "closed_on": ts(6, 1)},
			{"id": 3, "state": "DECLINED", "title": "Descartado", "author": user("beto"), "created_on": ts(5, 2), "updated_on": ts(6, 2), "closed_on": ts(6, 2)},
		})
	case "/pullrequests/1/comments":
		f.page(w, r, []map[string]any{
			{"id": 21, "content": map[string]any{"raw": "en esta línea"}, "inline": map[string]any{"path": "main.go", "to": 3}, "user": user("beto"), "created_on": ts(5, 3)},
			{"id": 22, "content": map[string]any{"raw": "borrador que nadie más ve"}, "pending": true, "user": user("ana"), "created_on": ts(5, 4)},
		})
	case "/pullrequests/3/comments":
		_, _ = w.Write([]byte(`{"values":[]}`))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func bitbucketEnv(t *testing.T) (*env, *fakeBitbucket) {
	e := newEnv(t)
	f := newFakeBitbucket(t)
	e.svc.Bases["bitbucket"] = f.srv.URL
	return e, f
}

// Sin issues ni wiki no es un error, y el commit de fusión abreviado se enlaza con su @N.
func TestBitbucketMigratesIntoAProject(t *testing.T) {
	e, f := bitbucketEnv(t)
	req := e.existing(migrate.PieceIssues, migrate.PiecePulls, migrate.PieceWiki)
	req.Provider, req.Repo, req.Token = "bitbucket", "https://bitbucket.org/acme/app", bbToken
	m := e.start(req)
	if m.Source != "bitbucket.org/acme/app" || m.Repo != "acme/app" {
		t.Fatalf("origen: %q %q", m.Source, m.Repo)
	}
	e.run(m.ID)
	if got := e.get(m.ID); got.State != migrate.StDone || got.TokenSealed != nil {
		t.Fatalf("migración: %s %s", got.State, got.Error)
	}
	if s := e.step(m.ID, migrate.PiecePulls); s.Total != 2 || s.Created != 2 || s.Unlinked != 0 {
		t.Errorf("pull requests: %+v %v", s, e.notes(m.ID))
	}
	if n := e.count("SELECT count(*) FROM pull_imports WHERE source = 'bitbucket.org/acme/app' AND tx = 5"); n != 1 {
		t.Errorf("el pull request unido debía colgar de @5: %d", n)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range f.auths {
		if a != "Bearer "+bbToken {
			t.Fatalf("cabecera: %q", a)
		}
	}
	for _, u := range f.uris {
		if strings.Contains(u, bbToken) {
			t.Error("el token viajó en la dirección: " + u)
		}
		if strings.Contains(u, "/issues") || strings.Contains(u, "wiki") {
			t.Error("se pidió algo que Bitbucket ya no tiene: " + u)
		}
	}
}

func TestBitbucketAccountVisibilityNeverRises(t *testing.T) {
	e, f := bitbucketEnv(t)
	e.svc.EnqueueAccount = func(context.Context, pgx.Tx, uuid.UUID) error { return nil }
	f.account = []map[string]any{
		{"full_name": "acme/abierto", "is_private": false, "size": 2048},
		{"full_name": "acme/secreto", "is_private": true},
		{"full_name": "acme/sinDato"},
		{"full_name": "otro/ajeno", "is_private": false},
	}
	b, err := e.svc.ListAccount(e.ctx, e.caller(e.admin), migrate.AccountRequest{Provider: "bitbucket", Account: "bitbucket.org/acme", Token: bbToken, Org: e.org})
	if err != nil {
		t.Fatal(err)
	}
	items := e.items(b)
	if b.Server != "" || b.Account != "acme" || len(items) != 3 {
		t.Fatalf("tanda: %q %q %d", b.Server, b.Account, len(items))
	}
	paths := []string{"acme/abierto", "acme/secreto", "acme/sinDato"}
	choice := e.choice(b, authz.VisPublic, paths...)
	choice.Pieces = []string{migrate.PiecePulls}
	e.startAccount(e.admin, b, choice)
	for _, p := range paths {
		e.advance(b)
		e.finishChild(b, p)
	}
	e.advance(b)
	var got []string
	for _, in := range e.code.started {
		got = append(got, in.Name+"="+in.Visibility)
	}
	if strings.Join(got, " ") != "abierto=public secreto=private sindato=private" {
		t.Errorf("visibilidades: %v", got)
	}
}

func TestAbbreviatedCommitOnlyIfItIsUnique(t *testing.T) {
	ix := migrate.NewIndex(2, map[string]uint64{
		"abcdef0123450000000000000000000000000000": 1,
		"abcdef0123451111111111111111111111111111": 2,
	})
	for sha, want := range map[string]uint64{"abcdef0123450": 1, "ABCDEF0123451": 2, "abcdef012345": 0, "abcdef": 0, "ffffffffffff": 0} {
		if got := ix.Find(sha).Tx; got != want {
			t.Errorf("%s: @%d, se esperaba @%d", sha, got, want)
		}
	}
}

func TestBitbucketAccountThatDoesNotExist(t *testing.T) {
	e, _ := bitbucketEnv(t)
	_, err := e.svc.ListAccount(e.ctx, e.caller(e.admin), migrate.AccountRequest{Provider: "bitbucket", Account: "nadie", Org: e.org})
	wantKind(t, err, accounts.KindInvalid)
}
