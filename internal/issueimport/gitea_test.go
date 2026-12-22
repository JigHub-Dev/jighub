package issueimport_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"jighub/internal/issueimport"
)

// Pruebas del cliente de Gitea y Forgejo contra un servidor falso: la forma de las respuestas es la de la API v1. No
// necesitan base de datos.

func TestGiteaParse(t *testing.T) {
	for _, c := range []struct{ server, repo, wantServer, wantPath string }{
		{"", "https://codeberg.org/acme/app", "https://codeberg.org", "acme/app"},
		{"", "https://Git.Ejemplo.test/acme/app.git", "https://git.ejemplo.test", "acme/app"},
		{"", "https://codeberg.org/acme/app/issues", "https://codeberg.org", "acme/app"},
		{"", "codeberg.org/acme/app", "https://codeberg.org", "acme/app"},
		{"git.ejemplo.test", "acme/app", "https://git.ejemplo.test", "acme/app"},
		{"https://git.ejemplo.test/", "git.ejemplo.test/acme/app", "https://git.ejemplo.test", "acme/app"},
		// La dirección completa manda sobre el servidor.
		{"https://otro.test", "https://codeberg.org/acme/app", "https://codeberg.org", "acme/app"},
		// Bajo una subruta.
		{"https://git.ejemplo.test/gitea/", "acme/app", "https://git.ejemplo.test/gitea", "acme/app"},
		{"", "https://git.ejemplo.test/gitea/acme/app.git", "https://git.ejemplo.test/gitea", "acme/app"},
		{"", "git.ejemplo.test/gitea/acme/app", "https://git.ejemplo.test/gitea", "acme/app"},
		{"", "https://git.ejemplo.test/gitea/acme/app/issues/3", "https://git.ejemplo.test/gitea", "acme/app"},
		{"https://git.ejemplo.test/gitea", "https://git.ejemplo.test/gitea/acme/wiki", "https://git.ejemplo.test/gitea", "acme/wiki"},
		{"", "https://git.ejemplo.test/gitea/acme/wiki.git", "https://git.ejemplo.test/gitea", "acme/wiki"},
	} {
		p, err := issueimport.ParseGitea(c.server, c.repo)
		if err != nil || p.Server != c.wantServer || p.Path != c.wantPath {
			t.Errorf("%q %q: %+v, %v", c.server, c.repo, p, err)
		}
	}
	for _, c := range []struct{ server, repo string }{
		{"", "acme/app"}, // sin servidor no hay a dónde mandar el token
		{"", "john.doe/app/issues"},
		{"", "http://git.ejemplo.test/acme/app"},
		{"http://git.ejemplo.test", "acme/app"},
		{"https://git.ejemplo.test/gitea/..", "acme/app"},
		{"https://git.ejemplo.test/%2e%2e", "acme/app"},
		{"https://git.ejemplo.test/a//b", "acme/app"},
		{"", "https://git.ejemplo.test/gitea/../acme/app"},
		{"https://u:p@git.ejemplo.test", "acme/app"},
		{"", "https://git.ejemplo.test/acme/app?token=x"},
		{"git.ejemplo.test", "acme/.."},
		{"git.ejemplo.test", "acme"},
	} {
		if p, err := issueimport.ParseGitea(c.server, c.repo); err == nil {
			t.Errorf("%q %q no debería aceptarse: %+v", c.server, c.repo, p)
		}
	}
	for _, c := range []struct{ server, account string }{
		{"", "https://codeberg.org/acme"}, {"", "codeberg.org/acme"}, {"codeberg.org", "acme"},
	} {
		p, err := issueimport.ParseGiteaAccount(c.server, c.account)
		if err != nil || p.Server != "https://codeberg.org" || p.Path != "acme" {
			t.Errorf("%q %q: %+v, %v", c.server, c.account, p, err)
		}
	}
	for _, c := range []struct{ server, account string }{
		{"", "acme"}, {"", "http://codeberg.org/acme"}, {"https://otro.test", "https://codeberg.org/acme"}, {"codeberg.org", "acme/app"},
	} {
		if p, err := issueimport.ParseGiteaAccount(c.server, c.account); err == nil {
			t.Errorf("%q %q no debería aceptarse: %+v", c.server, c.account, p)
		}
	}
}

// La dirección que se guarda para volver a abrir un repositorio tiene que dar el mismo.
func TestGiteaRefOpensTheSameRepository(t *testing.T) {
	for _, repo := range []string{"acme/app", "acme/wiki", "issues/releases"} {
		for _, server := range []string{"https://git.ejemplo.test", "https://git.ejemplo.test/gitea"} {
			p, err := issueimport.ParseGitea(server, repo)
			if err != nil {
				t.Fatalf("%q %q: %v", server, repo, err)
			}
			q, err := issueimport.ParseGitea("", p.Ref())
			if err != nil || q != p {
				t.Errorf("%q: %+v se vuelve %+v, %v", p.Ref(), p, q, err)
			}
		}
	}
	p, err := issueimport.ParseGiteaAccount("", "https://git.ejemplo.test/gitea/acme")
	if err != nil || p.Server != "https://git.ejemplo.test/gitea" || p.Path != "acme" {
		t.Errorf("cuenta: %+v, %v", p, err)
	}
}

// Con subruta, ni una redirección a la misma máquina saca el token del prefijo.
func TestGiteaRedirectStaysUnderThePrefix(t *testing.T) {
	var mu sync.Mutex
	var outside []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/gitea/") {
			mu.Lock()
			outside = append(outside, r.URL.Path)
			mu.Unlock()
			return
		}
		http.Redirect(w, r, "/otra-cosa/x", http.StatusFound)
	}))
	defer srv.Close()
	g := giteaClient(t, srv.URL+"/gitea/api/v1", "token-de-prueba")
	if _, err := g.Repository(context.Background()); err == nil {
		t.Error("una redirección fuera del prefijo no se sigue")
	}
	err := g.Attachment(context.Background(), "aaaa-1111", func(io.Reader) error { return nil })
	if !errors.Is(err, issueimport.ErrAttachment) {
		t.Errorf("adjunto: %v", err)
	}
	if err := g.Attachment(context.Background(), "../x", func(io.Reader) error { return nil }); !errors.Is(err, issueimport.ErrAttachment) {
		t.Errorf("identificador: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(outside) > 0 {
		t.Errorf("salió del prefijo: %v", outside)
	}
}

func TestGiteaVisibilityInDoubtIsPrivate(t *testing.T) {
	for body, want := range map[string]string{
		`{"private":false,"owner":{"visibility":"public"}}`:                 "public",
		`{"private":false,"owner":{"visibility":"limited"}}`:                "internal",
		`{"private":false,"owner":{"visibility":"private"}}`:                "private",
		`{"private":false,"internal":true,"owner":{"visibility":"public"}}`: "private",
		`{"private":true,"owner":{"visibility":"public"}}`:                  "private",
		`{"owner":{"visibility":"public"}}`:                                 "private",
		`{"private":false}`:                                                 "private",
	} {
		var r issueimport.GiteaRepo
		if err := json.Unmarshal([]byte(body), &r); err != nil {
			t.Fatal(err)
		}
		if got := r.Visibility(); got != want {
			t.Errorf("%s: %q, se esperaba %q", body, got, want)
		}
	}
}

func giteaClient(t *testing.T, base, token string) *issueimport.Gitea {
	t.Helper()
	p, err := issueimport.ParseGitea("git.ejemplo.test", "acme/app")
	if err != nil {
		t.Fatal(err)
	}
	g := issueimport.NewGitea(token, p)
	g.Base = base
	return g
}

// Gitea solo lista del más nuevo al más antiguo, y uno que se abre a mitad empuja a los demás de página.
func TestGiteaIssuesArriveOldestFirstEvenWhenOneIsOpened(t *testing.T) {
	var mu sync.Mutex
	numbers := []int{5, 4, 3, 2, 1}
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		requests++
		if requests == 3 { // ya se entregó la última página
			numbers = append([]int{6}, numbers...)
		}
		const per = 2
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		from, to := min((page-1)*per, len(numbers)), min(page*per, len(numbers))
		out := []map[string]any{}
		for _, n := range numbers[from:to] {
			out = append(out, map[string]any{"number": n, "state": "open", "title": "i" + strconv.Itoa(n)})
		}
		w.Header().Set("X-Total-Count", strconv.Itoa(len(numbers)))
		w.Header().Set("Link", fmt.Sprintf(`<https://otro.invalid/x?page=%d>; rel="last"`, (len(numbers)+per-1)/per))
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(srv.Close)
	var got []int
	err := giteaClient(t, srv.URL, "").Issues(context.Background(), true, func(i issueimport.Issue) error {
		got = append(got, i.Number)
		return nil
	})
	if err != nil || !slices.Equal(got, []int{1, 2, 3, 4, 5, 6}) {
		t.Errorf("orden: %v, %v", got, err)
	}
}

func TestGiteaRedirectDoesNotTakeTheTokenAway(t *testing.T) {
	var mu sync.Mutex
	var stolen []string
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		stolen = append(stolen, r.Header.Get("Authorization"))
	}))
	t.Cleanup(other.Close)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	_, err := giteaClient(t, srv.URL, "secreto-de-prueba").Repository(context.Background())
	if err == nil {
		t.Error("una redirección a otra máquina no se sigue")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(stolen) != 0 {
		t.Errorf("la otra máquina recibió %d peticiones", len(stolen))
	}
}

func TestGiteaErrorsDoNotShowTheToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "token secreto-de-prueba" || r.URL.RawQuery != "" {
			t.Errorf("cabecera %q, consulta %q", r.Header.Get("Authorization"), r.URL.RawQuery)
		}
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"message":"falló con secreto-de-prueba"}`))
	}))
	t.Cleanup(srv.Close)
	_, err := giteaClient(t, srv.URL, "secreto-de-prueba").Repository(context.Background())
	if err == nil || errors.Is(err, issueimport.ErrAuth) || strings.Contains(err.Error(), "secreto-de-prueba") {
		t.Errorf("error: %v", err)
	}
}

// «Importar issues» suelto, sin migrar: el mismo cliente, elegido con origen «gitea» y el servidor con su subruta.
func TestGiteaStandaloneImport(t *testing.T) {
	e := setup(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/acme/app":
			_, _ = w.Write([]byte(`{"has_issues":true}`))
		case "/repos/acme/app/issues":
			w.Header().Set("X-Total-Count", "1")
			_, _ = w.Write([]byte(`[{"number":7,"title":"Uno","state":"open","user":{"login":"ana"},"comments":0,
				"created_at":"2026-01-02T10:00:00Z","updated_at":"2026-01-02T10:00:00Z"}]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	e.mgr.GiteaBase = srv.URL
	r, err := e.mgr.Start(context.Background(), e.cp, issueimport.StartInput{
		Kind: issueimport.KindGitea, Repo: "acme/app", Server: "https://git.ejemplo.test/gitea", IncludeClosed: true, By: "ana",
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if !e.mgr.Wait(r.ID, 10*time.Second) {
		t.Fatal("la importación no terminó")
	}
	out, _ := e.mgr.Get(r.ID)
	if out.Status != issueimport.Done || out.Created != 1 || out.Server != "https://git.ejemplo.test/gitea" || out.Repo != "acme/app" {
		t.Fatalf("resumen = %+v", out)
	}
}
