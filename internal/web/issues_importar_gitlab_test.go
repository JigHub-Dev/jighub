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

// gitlabFalso responde lo mínimo de la API v4 de GitLab para importar dos issues y uno confidencial.
func gitlabFalso(t *testing.T, tokens *[]string) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	root := "/api/v4/projects/acme%2Fsub%2Fapp"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*tokens = append(*tokens, r.Header.Get("PRIVATE-TOKEN"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.EscapedPath() {
		case root:
			_, _ = w.Write([]byte(`{"path_with_namespace":"acme/sub/app","issues_enabled":true}`))
		case root + "/issues_statistics":
			_, _ = w.Write([]byte(`{"statistics":{"counts":{"all":3,"opened":2,"closed":1}}}`))
		case root + "/issues":
			fmt.Fprint(w, `[
{"iid":1,"title":"Falla el inicio de sesión","description":"Pasa con #7 y @ana","state":"opened","web_url":"https://gitlab.example/acme/sub/app/-/issues/1","author":{"username":"octo"},"labels":[{"name":"bug","color":"#d73a4a","description":""}],"assignees":[],"user_notes_count":1,"confidential":false,"created_at":"2024-03-01T10:00:00.000Z","updated_at":"2024-03-02T10:00:00.000Z"},
{"iid":2,"title":"Confidencial","description":"no","state":"opened","author":{"username":"octo"},"labels":[],"assignees":[],"user_notes_count":0,"confidential":true,"created_at":"2024-03-01T11:00:00.000Z","updated_at":"2024-03-01T11:00:00.000Z"},
{"iid":3,"title":"Cerrado","description":"hecho","state":"closed","web_url":"https://gitlab.example/acme/sub/app/-/issues/3","author":{"username":"octo"},"closed_by":{"username":"maint"},"labels":[],"assignees":[],"user_notes_count":0,"confidential":false,"created_at":"2024-03-01T12:00:00.000Z","updated_at":"2024-03-04T10:00:00.000Z","closed_at":"2024-03-04T10:00:00.000Z"}]`)
		case root + "/issues/1/links", root + "/issues/3/links":
			fmt.Fprint(w, `[]`)
		case root + "/issues/1/notes":
			fmt.Fprint(w, `[{"id":8,"body":"cambió la etiqueta","author":{"username":"octo"},"created_at":"2024-03-02T08:00:00.000Z","system":true},
{"id":9,"body":"Yo también","author":{"username":"otra"},"created_at":"2024-03-02T09:00:00.000Z","system":false}]`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// Importar issues de GitLab por la web: mismo flujo que GitHub, con servidor propio y sin guardar el token.
func TestIssueImportWebGitLab(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	var tokens []string
	gl := gitlabFalso(t, &tokens)
	base := "/equipo/jig/issues"
	// Sin permiso del administrador, un GitLab de la red interna (aquí, el local) no se toca y el token no sale.
	w0 := e.post(t, base+"/importar", url.Values{"origen": {"gitlab"}, "repo": {"acme/sub/app"}, "servidor": {gl.URL}, "token": {"glpat-secreto_web"}}, nil)
	if w0.Code != http.StatusSeeOther || strings.HasPrefix(w0.Header().Get("Location"), base+"/importar/run/") || len(tokens) != 0 {
		t.Fatalf("red interna: %d %s (%d peticiones)", w0.Code, w0.Header().Get("Location"), len(tokens))
	}
	e.srv.AllowPrivateImport()

	// Un servidor que no es https (y no es localhost) vuelve al formulario con el motivo, sin pedir nada.
	w := e.post(t, base+"/importar", url.Values{"origen": {"gitlab"}, "repo": {"acme/sub/app"}, "servidor": {"http://gitlab.empresa.com"}}, nil)
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), base+"/importar?origen=gitlab&repo=") {
		t.Fatalf("servidor inválido: %d %s", w.Code, w.Header().Get("Location"))
	}
	if len(tokens) != 0 {
		t.Fatal("no debía hablar con ningún servidor")
	}
	w = e.post(t, base+"/importar", url.Values{"origen": {"gitlab"}, "repo": {"acme/sub/app"}, "servidor": {gl.URL}, "cerrados": {"on"}, "token": {"glpat-secreto_web"}}, nil)
	loc := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(loc, base+"/importar/run/") {
		t.Fatalf("iniciar: %d %s", w.Code, loc)
	}
	if strings.Contains(loc, "glpat") {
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
	if !regexp.MustCompile(`(?s)Nuevos</dt><dd>2<`).MatchString(page) || !regexp.MustCompile(`(?s)Comentarios</dt><dd>1<`).MatchString(page) || !regexp.MustCompile(`(?s)Confidenciales saltados</dt><dd>1<`).MatchString(page) {
		t.Fatalf("resumen: %s", page)
	}
	full := body(e.get(t, loc))
	if strings.Contains(full, "glpat") || !strings.Contains(full, "Importación de acme/sub/app") || !strings.Contains(full, "GitLab") {
		t.Fatal("la página de avance")
	}
	for _, a := range tokens {
		if a != "glpat-secreto_web" {
			t.Fatalf("PRIVATE-TOKEN = %q", a)
		}
	}
	var n int
	if err := e.pl.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE detail::text LIKE '%glpat%'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("token en la auditoría: %d %v", n, err)
	}
	if err := e.pl.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action = 'issues.import.finish' AND detail->>'origen' = 'gitlab' AND detail->>'repo' = 'acme/sub/app' AND (detail->>'importados')::int = 2`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("auditoría: %d %v", n, err)
	}
	list := body(e.get(t, base+"?q=is:open"))
	if !strings.Contains(list, "Falla el inicio de sesión") || strings.Contains(list, "Confidencial") {
		t.Fatalf("lista: %s", list[:min(len(list), 400)])
	}
	det := body(e.get(t, base+"/1"))
	if strings.Contains(det, `href="/equipo/jig/issues/7"`) || !strings.Contains(det, "Importado de") || !strings.Contains(det, "gitlab:octo") {
		t.Fatalf("detalle: %s", det[:min(len(det), 600)])
	}
	// «Importar otra vez» vuelve al formulario con origen, proyecto y servidor.
	if !strings.Contains(full, "origen=gitlab") || !strings.Contains(full, "servidor=") {
		t.Fatal("falta el enlace para importar otra vez")
	}
}
