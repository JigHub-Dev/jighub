package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Claves filtradas, paquetes, reportes de seguridad, tráfico y nombres sin vincular: ruta, método y lo mandado.
func TestClavesPaquetesReportes(t *testing.T) {
	var vista, cuerpo string
	const id = "0197f0a0-0000-7000-8000-000000000001"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		vista, cuerpo = r.Method+" "+r.URL.RequestURI(), string(b)
		w.Header().Set("Content-Type", "application/json")
		switch ruta := r.URL.Path; {
		case r.Method == http.MethodPut && strings.Contains(ruta, "/tags/"), r.Method == http.MethodDelete, strings.HasSuffix(ruta, "/state") && strings.Contains(ruta, "/secrets/"):
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(ruta, "/secrets/settings"):
			_, _ = w.Write([]byte(`{"detect":true,"hold":false}`))
		case strings.HasSuffix(ruta, "/secrets"):
			_, _ = w.Write([]byte(`{"data":[{"id":"x","label":"Clave de API","path":"a.env","line":3,"tx":7,"state":"open","held":true}]}`))
		case strings.HasSuffix(ruta, "/packages"):
			_, _ = w.Write([]byte(`{"data":[{"format":"npm","name":"a","project":"o/p","downloads":4}]}`))
		case strings.HasSuffix(ruta, "/packages/setup"):
			_, _ = w.Write([]byte(`{"publish_permission":"package.publish","can_publish":false,"publish_blocked":"Pide un token.","npmrc":"@o:registry=https://h/registry/npm/"}`))
		case strings.Contains(ruta, "/packages/"):
			_, _ = w.Write([]byte(`{"format":"npm","name":"a","keep_versions":0,"versions":[{"version":"1.0.0","tx":7,"tags":["latest"]}]}`))
		case strings.HasSuffix(ruta, "/security-reports") && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"data":[{"id":"` + id + `","state":"publicado","title":"Fuga"}]}`))
		case strings.Contains(ruta, "/security-reports"):
			_, _ = w.Write([]byte(`{"id":"` + id + `","state":"abierto","title":"Fuga","affected":"1.x","messages":[{"author":"ana","body":"visto","maintainer":true}]}`))
		case strings.HasSuffix(ruta, "/traffic"):
			_, _ = w.Write([]byte(`{"views":5,"days":[{"day":"2026-12-22","views":5,"visitors":2}],"pages":[{"path":"/o/p","views":5}],"referrers":[]}`))
		default:
			_, _ = w.Write([]byte(`{"data":[{"name":"bot-viejo","changes":3,"projects":["o/p"]}]}`))
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, c := range []struct {
		orden               []string
		pide, mandado, sale string
	}{
		{[]string{"claves-filtradas", "o/p", "--estado", "abierta"}, "GET /api/v1/projects/o/p/secrets?state=open", "", "a.env:3  @7  abierta, retenida"},
		{[]string{"clave-filtrada", "marcar", "o/p", id, "falsa"}, "PUT /api/v1/projects/o/p/secrets/" + id + "/state", `{"state":"false_positive"}`, "Marcada como falsa."},
		{[]string{"clave-filtrada", "ajustes", "o/p"}, "GET /api/v1/projects/o/p/secrets/settings", "", "Buscar claves si, retener lo que las traiga no."},
		{[]string{"clave-filtrada", "ajustes", "o/p", "--retener", "si"}, "PUT /api/v1/projects/o/p/secrets/settings", `{"hold":true}`, "Buscar claves"},
		{[]string{"paquetes", "o/p"}, "GET /api/v1/projects/o/p/packages", "", "4 descargas"},
		{[]string{"organizacion", "paquetes", "o"}, "GET /api/v1/orgs/o/packages", "", "npm  a"},
		{[]string{"paquete", "ver", "o/p", "npm", "@x/a"}, "GET /api/v1/projects/o/p/packages/npm/@x%2Fa", "", "1.0.0  latest  de @7"},
		{[]string{"paquete", "como", "o/p"}, "GET /api/v1/projects/o/p/packages/setup", "", "@o:registry=https://h/registry/npm/"},
		// Las listas dan «@org/nombre»; la ruta lleva solo el nombre.
		{[]string{"paquete", "ver", "o/p", "npm", "@o/a"}, "GET /api/v1/projects/o/p/packages/npm/a", "", "1.0.0  latest"},
		{[]string{"paquete", "etiquetar", "o/p", "npm", "a", "beta", "1.0.0"}, "PUT /api/v1/projects/o/p/packages/npm/a/tags/beta", `{"version":"1.0.0"}`, "beta está en 1.0.0"},
		{[]string{"paquete", "desetiquetar", "o/p", "npm", "a", "beta"}, "DELETE /api/v1/projects/o/p/packages/npm/a/tags/beta", "", "Quitada"},
		{[]string{"reportes-seguridad", "o/p"}, "GET /api/v1/projects/o/p/security-reports", "", "publicado  Fuga"},
		{[]string{"reporte-seguridad", "ver", "o/p", id}, "GET /api/v1/projects/o/p/security-reports/" + id, "", "ana (mantiene)"},
		{[]string{"reporte-seguridad", "crear", "o/p", "--titulo", "Fuga", "--afecta", "1.x", "--texto", "pasa esto"}, "POST /api/v1/projects/o/p/security-reports",
			`{"affected":"1.x","body":"pasa esto","credit":true,"title":"Fuga"}`, "abierto  Fuga"},
		{[]string{"reporte-seguridad", "responder", "o/p", id, "--texto", "visto"}, "POST /api/v1/projects/o/p/security-reports/" + id + "/messages", `{"body":"visto"}`, "Escrito."},
		{[]string{"reporte-seguridad", "estado", "o/p", id, "aceptado"}, "POST /api/v1/projects/o/p/security-reports/" + id + "/state", `{"note":"","state":"aceptado"}`, "Reporte aceptado."},
		{[]string{"trafico", "o/p"}, "GET /api/v1/projects/o/p/traffic", "", "Visitas en 14 días: 5."},
		{[]string{"organizacion", "nombres-sin-vincular", "o"}, "GET /api/v1/orgs/o/unlinked-names", "", "bot-viejo  3 cambios"},
	} {
		code, out, errs := correr(dir, c.orden...)
		if code != salidaBien || vista != c.pide || cuerpo != c.mandado || !strings.Contains(out, c.sale) {
			t.Errorf("%v: %d %q %q %q %s", c.orden, code, vista, cuerpo, out, errs)
		}
	}
	vista = ""
	for _, orden := range [][]string{
		{"claves-filtradas", "o/p", "--estado", "x"},
		{"clave-filtrada", "marcar", "o/p", id, "borrada"},
		{"paquete", "ver", "o/p", "npm", ".."},
		{"reporte-seguridad", "estado", "o/p", id, "descartado"},
		{"reporte-seguridad", "crear", "o/p", "--titulo", "Fuga"},
	} {
		if code, _, _ := correr(dir, orden...); code != salidaUso || vista != "" {
			t.Errorf("%v: %d %q", orden, code, vista)
		}
	}
}
