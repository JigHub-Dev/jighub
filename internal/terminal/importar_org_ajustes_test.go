package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// Del ajustes.json se monta lo que aprieta, nunca lo que aflojaría; lo que el servidor niega y lo demás queda a mano.
func TestOrgImportarAjustes(t *testing.T) {
	var mu sync.Mutex
	var vistas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cuerpo, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		vistas = append(vistas, r.Method+" "+r.URL.Path+" "+string(cuerpo))
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/nueva/uno":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"no"}}`))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/proposals/settings"):
			_, _ = w.Write([]byte(`{"review_dismiss_on_push":true,"review_min":1}`))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/trunk-settings"):
			_, _ = w.Write([]byte(`{"per_owner":2,"principal_purpose":""}`))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/protected-markers"):
			_, _ = w.Write([]byte(`{"patterns":["estable"]}`))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/autolinks"):
			_, _ = w.Write([]byte(`{"data":[]}`))
		case r.Method == http.MethodPut && strings.Contains(string(cuerpo), "label_rules"):
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"code":"forbidden","message":"solo una persona"}}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	carpeta := t.TempDir()
	if err := os.WriteFile(filepath.Join(carpeta, "organizacion-acme-20300101-0000.json"), []byte(strings.Replace(mudanzaJSONPrueba, "{", `{"tableros":[{"numero":1}],`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	zipUno := mudanzaZipPrueba(t, map[string]string{"tableros/1.json": `{}`, "ajustes.json": `{"reglas":{"pide_revision":true},"entornos":[{"nombre":"prod"}],"automatizaciones":[],
"propuestas":{"exige_revision":true,"retira_el_visto_bueno_al_cambiar":false,"vistos_buenos_minimos":2,"etiquetas_por_ruta":"docs/ = docs"},
"troncos":{"por_responsable":9,"marcadores_protegidos":["v*"]},
"referencias_automaticas":[{"prefijo":"JIRA-","direccion":"https://j.example/<num>"}]}`})
	if err := os.WriteFile(filepath.Join(carpeta, "proyecto-acme-uno.zip"), zipUno, 0o600); err != nil {
		t.Fatal(err)
	}

	code, out, errs := correr(dir, "org", "importar", carpeta, "nueva", "--sin-codigo", "--si")
	if code != salidaBien {
		t.Fatalf("%d %q %s", code, out, errs)
	}
	for _, quiero := range []string{
		`PUT /api/v1/projects/nueva/uno/proposals/settings {"review_required":true}`,
		`PUT /api/v1/projects/nueva/uno/proposals/settings {"review_min":2}`,
		`PUT /api/v1/projects/nueva/uno/protected-markers {"patterns":["estable","v*"]}`,
		`POST /api/v1/projects/nueva/uno/autolinks `,
	} {
		if !slices.ContainsFunc(vistas, func(v string) bool { return strings.HasPrefix(v, quiero) }) {
			t.Errorf("falta %q en %q", quiero, vistas)
		}
	}
	if slices.ContainsFunc(vistas, func(v string) bool {
		return !strings.HasPrefix(v, "GET ") && (strings.Contains(v, "review_dismiss_on_push") || strings.Contains(v, "per_owner"))
	}) {
		t.Errorf("se aflojó algo: %q", vistas)
	}
	for _, quiero := range []string{"entornos, reglas", "tableros de planificación: tableros (1)", "carpeta tableros/", "solo una persona", "retirar el visto bueno al cambiar", "cupo de troncos"} {
		if !strings.Contains(out, quiero) {
			t.Errorf("a mano: falta %q en %q", quiero, out)
		}
	}
}
