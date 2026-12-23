package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Lo que entró en Código después de permisos_codigo_noche_test.go (qué cambió debajo, comentar un archivo entero, duplicar y
// permiso de ejecución, resumen entre proyectos y desde una versión, webhooks por rutas, 304): quien no puede no recibe
// contenido, recuentos ni existencia, y un token de solo lectura no escribe.
func TestPermisosDeCodigoTardioEnTabla(t *testing.T) {
	n := nadaQueVer(t)
	n.conTodasLasRutas(t)
	f := n.fixture

	// gate: "" basta con leer; "comment" y "propose" escriben y en un público los puede cualquiera con cuenta; "settings" pide
	// administrar el proyecto.
	routes := []struct{ method, path, body, gate string }{
		{"GET", "/changed?since=1", "", ""},
		{"GET", "/changed?since=1&path=secreto.go:1-2&wait=5", "", ""},
		{"GET", "/changed?since=1&symbol=Secreto", "", ""},
		{"GET", "/changed?since=1&symbol=secreto.go%23Secreto", "", ""},
		{"GET", "/changed?since=99999", "", ""}, // «pasa de la punta» diría cuál es la punta
		{"GET", "/changed?since=x", "", ""},
		{"GET", "/land-status?since=1&path=secreto.go", "", ""},
		{"GET", "/comparison/review-summary?with=acme/abierto", "", ""},
		{"GET", "/comparison?with=acme/abierto&path=secreto.go&ignore_space=true&context=0", "", ""},
		{"GET", "/proposals/1/review-summary?since=1", "", ""},
		{"GET", "/proposals/1/review-summary?since=review", "", ""},
		{"GET", "/symbols/definition?name=Secreto&path=secreto.go&line=3", "", ""},
		{"GET", "/changes/2/comments", "", ""},
		{"GET", "/proposals/1/comments", "", ""},
		{"POST", "/changes/2/comments", `{"path":"secreto.go","body":"x"}`, "comment"},
		{"POST", "/changes/2/comments", `{"path":"no-cambia.go","body":"x"}`, "comment"}, // ni «ese archivo no cambia»
		{"POST", "/proposals/1/comments", `{"path":"secreto.go","body":"x"}`, "comment"},
		{"POST", "/proposals/1/verdicts", `{"version":1,"verdict":"comment","comments":[{"path":"secreto.go","body":"x"}]}`, "comment"},
		{"POST", "/move", `{"path":"secreto.go","to":"copia.go","copy":true}`, "propose"},
		{"POST", "/move", `{"path":"secreto.go","executable":true}`, "propose"},
		{"POST", "/move", `{"path":"secreto.go","to":"copia.go","copy":true,"dry_run":true}`, "propose"},
		{"GET", "/webhooks", "", "settings"},
		{"POST", "/webhooks", `{"name":"n","url":"https://ejemplo.com/x","paths":["secreto.go"]}`, "settings"},
	}

	answer := func(method, path, token, body string) (int, string, string, int) {
		code, obj, _ := f.send(method, path, token, body)
		e, _ := obj["error"].(map[string]any)
		msg, _ := e["message"].(string)
		return code, errCode(obj), msg, len(obj)
	}
	hidden := func(who, token, method, path, body string) {
		t.Helper()
		ghost := strings.ReplaceAll(path, "acme/cerrado", "acme/noexiste")
		code, kind, msg, keys := answer(method, path, token, body)
		gcode, gkind, gmsg, _ := answer(method, ghost, token, body)
		if code != gcode || kind != gkind || msg != gmsg {
			t.Errorf("%s: %s %s se distingue de lo que no existe: %d %s %q / %d %s %q", who, method, path, code, kind, msg, gcode, gkind, gmsg)
		}
		anonymous := token == "" && code == 401
		missing := code == 404 && strings.HasPrefix(msg, "No existe ese proyecto o no ")
		if (!anonymous && !missing) || keys != 1 {
			t.Errorf("%s: %s %s: %d %s %q (%d campos)", who, method, path, code, kind, msg, keys)
		}
	}

	for _, r := range routes {
		for _, who := range n.blind {
			hidden(who.who, who.token, r.method, "/api/v1/projects/acme/cerrado"+r.path, r.body)
		}
		if r.gate == "" {
			continue
		}
		for _, project := range []string{"cerrado", "abierto"} {
			if code, kind, msg, _ := answer(r.method, "/api/v1/projects/acme/"+project+r.path, n.readOnly, r.body); code != 403 {
				t.Errorf("solo lectura: %s %s en %s: %d %s %q", r.method, r.path, project, code, kind, msg)
			}
		}
		if r.gate == "settings" {
			if code, kind, msg, _ := answer(r.method, "/api/v1/projects/acme/abierto"+r.path, n.outside, r.body); code != 403 {
				t.Errorf("de otra organización: %s %s en el público: %d %s %q", r.method, r.path, code, kind, msg)
			}
		}
	}
	// El otro lado de la comparación va en la consulta.
	for _, who := range n.blind {
		hidden(who.who, who.token, "GET", "/api/v1/projects/acme/abierto/comparison/review-summary?with=acme/cerrado", "")
	}
	if got := n.asked.Load(); got != 0 {
		t.Errorf("jig recibió %d peticiones de quien no podía", got)
	}

	// Una lectura condicional se decide después del permiso: con la etiqueta buena, quien no puede no recibe 304.
	conditional := func(path, token, tag string) (int, string) {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if tag != "" {
			req.Header.Set("If-None-Match", tag)
		}
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, req)
		return w.Code, w.Header().Get("ETag")
	}
	for _, p := range []string{"/file?path=secreto.go", "/file?path=secreto.go&format=raw", "/file?path=secreto.go&format=sha256",
		"/tree?changes=true", "/changed?since=1", "/size", "/card"} {
		path := "/api/v1/projects/acme/cerrado" + p
		_, tag := conditional(path, n.readOnly, "")
		tags := []string{"*"}
		if tag != "" {
			tags = append(tags, tag)
		}
		for _, who := range n.blind {
			plain, _ := conditional(path, who.token, "")
			for _, x := range tags {
				if code, leaked := conditional(path, who.token, x); code != plain || (code != 401 && code != 404) || leaked != "" {
					t.Errorf("%s: %s con If-None-Match %q: %d (sin ella %d), ETag %q", who.who, p, x, code, plain, leaked)
				}
			}
		}
	}
}
