package web_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// githubFalso responde lo mínimo de la API de GitHub para importar dos issues y un pull request.
func githubFalso(t *testing.T, tokens *[]string) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*tokens = append(*tokens, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/repos/acme/app":
			_, _ = w.Write([]byte(`{"full_name":"acme/app","has_issues":true}`))
		case strings.HasPrefix(r.URL.Path, "/search/"):
			_, _ = w.Write([]byte(`{"total_count":2}`))
		case r.URL.Path == "/repos/acme/app/issues":
			fmt.Fprint(w, `[
{"number":1,"title":"Falla el inicio de sesión","body":"Pasa con #7 y @ana","state":"open","html_url":"https://github.com/acme/app/issues/1","user":{"login":"octo"},"labels":[{"name":"bug","color":"d73a4a"}],"assignees":[],"comments":1,"created_at":"2024-03-01T10:00:00Z","updated_at":"2024-03-02T10:00:00Z"},
{"number":2,"title":"Un PR","body":"","state":"open","pull_request":{"url":"x"},"user":{"login":"octo"},"labels":[],"assignees":[],"comments":0,"created_at":"2024-03-01T11:00:00Z","updated_at":"2024-03-01T11:00:00Z"},
{"number":3,"title":"Cerrado","body":"hecho","state":"closed","state_reason":"completed","html_url":"https://github.com/acme/app/issues/3","user":{"login":"octo"},"closed_by":{"login":"maint"},"labels":[],"assignees":[],"comments":0,"created_at":"2024-03-01T12:00:00Z","updated_at":"2024-03-04T10:00:00Z","closed_at":"2024-03-04T10:00:00Z"}]`)
		case r.URL.Path == "/repos/acme/app/issues/1/comments":
			fmt.Fprint(w, `[{"id":9,"body":"Yo también","html_url":"https://github.com/acme/app/issues/1#issuecomment-9","user":{"login":"otra"},"created_at":"2024-03-02T09:00:00Z","updated_at":"2024-03-02T09:00:00Z"}]`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// Importar issues de GitHub por la web: solo con project.settings, con avance por htmx y sin guardar el token.
func TestIssueImportWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	var tokens []string
	gh := githubFalso(t, &tokens)
	e.srv.SetGitHubAPI(gh.URL)
	base := "/equipo/jig/issues"

	if b := body(e.get(t, base)); !strings.Contains(b, "Importar issues") {
		t.Fatal("la lista de issues ofrece importar a quien administra")
	}
	b := body(e.get(t, base+"/importar"))
	for _, want := range []string{`name="origen"`, `value="github"`, `value="gitlab"`, `name="repo"`, `name="servidor"`, `type="password"`, "no se guarda", `name="cerrados"`, ">Importar<"} {
		if !strings.Contains(b, want) {
			t.Fatalf("falta %q en el formulario", want)
		}
	}
	// Un repositorio mal escrito vuelve al formulario con el motivo.
	w := e.post(t, base+"/importar", url.Values{"origen": {"github"}, "repo": {"no es un repo"}}, nil)
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), base+"/importar?origen=github&repo=") {
		t.Fatalf("repo inválido: %d %s", w.Code, w.Header().Get("Location"))
	}
	// Importar con token.
	w = e.post(t, base+"/importar", url.Values{"origen": {"github"}, "repo": {"acme/app"}, "cerrados": {"on"}, "token": {"ghp_secreto_web"}}, nil)
	loc := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(loc, base+"/importar/run/") {
		t.Fatalf("iniciar: %d %s", w.Code, loc)
	}
	if strings.Contains(loc, "ghp_") {
		t.Fatal("el token no puede ir en la URL")
	}
	var page string
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		page = body(e.get(t, loc+"/estado"))
		if !strings.Contains(page, "hx-get") {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if strings.Contains(page, "hx-get") || !strings.Contains(page, "Terminada") {
		t.Fatalf("la importación debía terminar: %s", page)
	}
	if !regexp.MustCompile(`(?s)Nuevos</dt><dd>2<`).MatchString(page) || !regexp.MustCompile(`(?s)Comentarios</dt><dd>1<`).MatchString(page) || !regexp.MustCompile(`(?s)Pull requests saltados</dt><dd>1<`).MatchString(page) {
		t.Fatalf("resumen: %s", page)
	}
	full := body(e.get(t, loc))
	if strings.Contains(full, "ghp_") || !strings.Contains(full, "Importación de acme/app") {
		t.Fatal("la página de avance")
	}
	for _, a := range tokens {
		if a != "Bearer ghp_secreto_web" {
			t.Fatalf("Authorization = %q", a)
		}
	}
	// El token no quedó en la base: ninguna tabla lo lleva.
	var n int
	if err := e.pl.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE detail::text LIKE '%ghp_%'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("token en la auditoría: %d %v", n, err)
	}
	// Auditoría: quién importó, desde qué repositorio y cuántos.
	if err := e.pl.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action = 'issues.import.finish' AND detail->>'repo' = 'acme/app' AND (detail->>'importados')::int = 2`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("auditoría: %d %v", n, err)
	}
	// Los issues están en la lista con su texto neutralizado.
	list := body(e.get(t, base+"?q=is:open"))
	if !strings.Contains(list, "Falla el inicio de sesión") {
		t.Fatalf("lista: %s", list[:min(len(list), 400)])
	}
	det := body(e.get(t, base+"/1"))
	if strings.Contains(det, `href="/equipo/jig/issues/7"`) || !strings.Contains(det, "Importado de") || !strings.Contains(det, "github:octo") {
		t.Fatalf("detalle: %s", det[:min(len(det), 600)])
	}
	// Quien no administra no ve el enlace ni la página; un anónimo, tampoco.
	if w := e.anon(t, base+"/importar"); w.Code == http.StatusOK {
		t.Fatal("un anónimo no importa")
	}
	if w := e.get(t, base+"/importar/run/no-existe"); w.Code != http.StatusNotFound {
		t.Fatalf("importación desconocida: %d", w.Code)
	}
}
