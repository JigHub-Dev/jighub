package issueimport_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"jighub/internal/issueimport"
)

const (
	assetToken  = "ghp_SECRETO-DE-PRUEBA"
	assetSecret = "0123456789abcdef0123456789abcdef"
)

// seen apunta lo que recibió un servidor falso.
type seen struct {
	mu      sync.Mutex
	uris    []string
	headers []http.Header
}

func (s *seen) note(r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.uris = append(s.uris, r.URL.RequestURI())
	s.headers = append(s.headers, r.Header.Clone())
}

func (s *seen) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.uris)
}

// noSecrets falla si alguna petición llevó una credencial.
func (s *seen) noSecrets(t *testing.T) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, h := range s.headers {
		if h.Get("Authorization") != "" || h.Get("PRIVATE-TOKEN") != "" || h.Get("Cookie") != "" || h.Get("Referer") != "" {
			t.Errorf("al almacén viajó algo de más: %v", h)
		}
		if strings.Contains(s.uris[i], assetToken) {
			t.Error("el token viajó en la dirección")
		}
	}
}

// assetStore es el almacén al que redirige el origen: https y en otra dirección.
func assetStore(t *testing.T, h http.HandlerFunc) (*httptest.Server, *seen) {
	t.Helper()
	got := &seen{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.note(r)
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, got
}

func assetOrigin(t *testing.T, location string) (*httptest.Server, *seen) {
	t.Helper()
	got := &seen{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.note(r)
		http.Redirect(w, r, location, http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	return srv, got
}

func assetGitHub(origin *httptest.Server) *issueimport.GitHub {
	g := issueimport.NewGitHub(assetToken, issueimport.Repo{Owner: "acme", Name: "app"})
	g.Base = origin.URL
	return g
}

func readInto(out *string) func(io.Reader) error {
	return func(r io.Reader) error {
		b, err := io.ReadAll(r)
		*out = string(b)
		return err
	}
}

func TestGitHubAssetRedirectGoesWithoutToken(t *testing.T) {
	store, inStore := assetStore(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "datos") })
	origin, inOrigin := assetOrigin(t, store.URL+"/b/app.bin?firma=xyz")
	g := assetGitHub(origin)
	g.Hop = store.Client().Transport
	var body string
	if err := g.Attachment(context.Background(), "77", readInto(&body)); err != nil || body != "datos" {
		t.Fatalf("descarga: %q %v", body, err)
	}
	if inOrigin.count() != 1 || inOrigin.uris[0] != "/repos/acme/app/releases/assets/77" {
		t.Fatalf("petición a la API: %v", inOrigin.uris)
	}
	if h := inOrigin.headers[0]; h.Get("Authorization") != "Bearer "+assetToken || h.Get("Accept") != "application/octet-stream" {
		t.Fatalf("cabeceras a la API: %v", h)
	}
	if inStore.count() != 1 {
		t.Fatalf("almacén: %v", inStore.uris)
	}
	inStore.noSecrets(t)
}

func TestGitHubAssetRedirectRules(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("se siguió una redirección a http") }))
	t.Cleanup(plain.Close)
	origin, _ := assetOrigin(t, plain.URL+"/x")
	if err := assetGitHub(origin).Attachment(context.Background(), "1", readInto(new(string))); !errors.Is(err, issueimport.ErrAttachment) {
		t.Fatalf("a http: %v", err)
	}

	// Sin cambiar Hop, netguard no deja que la redirección entre en la red interna.
	inner, inInner := assetStore(t, func(http.ResponseWriter, *http.Request) {})
	origin, _ = assetOrigin(t, inner.URL+"/x")
	err := assetGitHub(origin).Attachment(context.Background(), "1", readInto(new(string)))
	if !errors.Is(err, issueimport.ErrAttachment) || !strings.Contains(err.Error(), "red interna") || inInner.count() != 0 {
		t.Fatalf("a la red interna: %v (%d peticiones)", err, inInner.count())
	}

	// Con tope de saltos.
	loop, inLoop := assetStore(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, r.URL.Path+"x", http.StatusFound) })
	origin, _ = assetOrigin(t, loop.URL+"/x")
	g := assetGitHub(origin)
	g.Hop = loop.Client().Transport
	if err := g.Attachment(context.Background(), "1", readInto(new(string))); !errors.Is(err, issueimport.ErrAttachment) || inLoop.count() != 3 {
		t.Fatalf("saltos: %v (%d peticiones)", err, inLoop.count())
	}
	inLoop.noSecrets(t)

	if err := g.Attachment(context.Background(), "../1", readInto(new(string))); !errors.Is(err, issueimport.ErrAttachment) {
		t.Fatalf("identificador: %v", err)
	}
}

func TestGitLabUploadRedirectGoesWithoutToken(t *testing.T) {
	store, inStore := assetStore(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "datos") })
	origin, inOrigin := assetOrigin(t, store.URL+"/o/app.bin")
	p, err := issueimport.ParseGitLab(origin.URL, "grupo/proyecto")
	if err != nil {
		t.Fatal(err)
	}
	g := issueimport.NewGitLab(assetToken, p)
	g.Hop = store.Client().Transport
	var body string
	if err := g.Attachment(context.Background(), assetSecret+"/mi app.bin", readInto(&body)); err != nil || body != "datos" {
		t.Fatalf("descarga: %q %v", body, err)
	}
	if want := "/api/v4/projects/grupo%2Fproyecto/uploads/" + assetSecret + "/mi%20app.bin"; inOrigin.uris[0] != want {
		t.Fatalf("petición a la API: %v", inOrigin.uris)
	}
	if inOrigin.headers[0].Get("PRIVATE-TOKEN") != assetToken {
		t.Fatal("la API no recibió el token")
	}
	inStore.noSecrets(t)
	for _, id := range []string{assetSecret, assetSecret + "/..", assetSecret + "/a/b", "xx/a"} {
		if err := g.Attachment(context.Background(), id, readInto(&body)); !errors.Is(err, issueimport.ErrAttachment) {
			t.Errorf("identificador %q: %v", id, err)
		}
	}
}

func TestGitLabUploadLinks(t *testing.T) {
	p := issueimport.GitLabProject{Server: "https://gitlab.com", Path: "grupo/sub/proy"}
	up := "/uploads/" + assetSecret + "/"
	for link, want := range map[string]string{
		"https://gitlab.com/grupo/sub/proy" + up + "app.bin": "app.bin",
		"https://GitLab.com/Grupo/Sub/Proy" + up + "app.bin": "app.bin",
		"https://gitlab.com/-/project/7" + up + "a%20b.zip":  "a b.zip",
		"https://gitlab.com/-/project/8" + up + "a.zip":      "",
		"https://gitlab.com/otro/proy" + up + "a.zip":        "",
		"https://evil.test/grupo/sub/proy" + up + "a.zip":    "",
		"https://u@gitlab.com/grupo/sub/proy" + up + "a.zip": "",
		"https://gitlab.com/grupo/sub/proy" + up + "..":      "",
		"https://gitlab.com/grupo/sub/proy" + up + "a%2Fb":   "",
		"https://gitlab.com/grupo/sub/proy/-/releases/v1":    "",
	} {
		id, ok := p.Upload(link, 7)
		if ok != (want != "") || ok && id != assetSecret+"/"+want {
			t.Errorf("%s: %q %v", link, id, ok)
		}
	}
}
