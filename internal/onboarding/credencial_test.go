package onboarding_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/onboarding"
	"jighub/internal/rls"
)

func cloneWithToken(t *testing.T, raw, token string) error {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return onboarding.Clone(context.Background(), onboarding.CloneOpts{URL: u, Dir: filepath.Join(t.TempDir(), "r.git"), Token: token,
		AllowHTTP: true, AllowPrivate: true})
}

// Un repositorio que se movió: con token no se sigue la redirección (ni el servidor nuevo recibe nada) y se dice la dirección
// nueva, tanto si el viejo redirige a cualquiera como si solo a quien trae la credencial.
func TestCloneWithTokenDoesNotFollowRedirects(t *testing.T) {
	const token = "secreto-de-prueba"
	moved := serveGit(t, sampleRepo(t, t.TempDir()), token)
	if err := cloneWithToken(t, moved.URL+"/demo.git", token); err != nil {
		t.Fatalf("un privado con su token se clona: %v", err)
	}
	for name, private := range map[string]bool{"público": false, "privado": true} {
		old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/viejo.git/info/refs" {
				t.Errorf("%s: petición a %s", name, r.URL.Path)
			}
			if _, _, ok := r.BasicAuth(); private && !ok {
				w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			http.Redirect(w, r, moved.URL+"/demo.git/info/refs?"+r.URL.RawQuery, http.StatusMovedPermanently)
		}))
		before := moved.hits.Load()
		err := cloneWithToken(t, old.URL+"/viejo.git", token)
		old.Close()
		var f *onboarding.Failure
		if !errors.As(err, &f) || f.Code != onboarding.CodeMoved || !f.Permanent {
			t.Fatalf("%s: %v", name, err)
		}
		if !strings.Contains(f.Msg, "«"+moved.URL+"/demo.git»") || strings.Contains(f.Msg, token) {
			t.Errorf("%s: %q", name, f.Msg)
		}
		if got := moved.hits.Load(); got != before {
			t.Errorf("%s: el servidor nuevo recibió %d peticiones", name, got-before)
		}
	}
}

// Una importación pegada sin «.git», contra un origen que redirige a él como GitLab, se guarda completa y entra.
func TestImportCompletesTheGitSuffix(t *testing.T) {
	e := newEnv(t)
	const token = "secreto-de-prueba"
	gs := serveGit(t, sampleRepo(t, t.TempDir()), token)
	inner := gs.Config.Handler
	gs.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/demo/info/refs" {
			http.Redirect(w, r, "/demo.git/info/refs?"+r.URL.RawQuery, http.StatusMovedPermanently)
			return
		}
		inner.ServeHTTP(w, r)
	})
	imp, err := e.svc.StartImport(e.ctx, e.caller(e.owner), onboarding.ImportRequest{Org: e.org, URL: gs.URL + "/demo", Token: token,
		Visibility: authz.VisPrivate, History: true})
	if err != nil {
		t.Fatal(err)
	}
	if imp.SourceUrl != gs.URL+"/demo.git" {
		t.Fatalf("se guardó %q", imp.SourceUrl)
	}
	e.drain()
	if err := e.svc.Run(rls.WithOrg(e.ctx, e.org.ID), imp.ID, false); err != nil {
		t.Fatal(err)
	}
	if got := e.importState(imp.ID); got.State != onboarding.StDone {
		t.Fatalf("%s: %s", got.State, got.Error)
	}
}
