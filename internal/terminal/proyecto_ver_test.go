package terminal

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// Todo sale de rutas que ya existen; la que se niega se omite y se nombra, y con --json va lo que se leyó.
func TestProyectoVerJuntaLoQueHayQueSaber(t *testing.T) {
	respuestas := map[string]string{
		"":             `{"org":"o","slug":"p","name":"Tienda","visibility":"private","role":"developer","can":["project.read"],"sections":{"issues":true}}`,
		"/trunk":       `{"tip":9,"green":7,"status":"red","incident":true,"unverified":2,"agents_working":3}`,
		"/land-status": `{"can_land":false,"reasons":[{"reason":"Fuera de horario."}]}`,
		"/rules":       `{"effective":{"require_review":true}}`,
		"/tree":        `{"entries":[{"path":"AGENTS.md","kind":"file"},{"path":"main.go","kind":"file"}]}`,
		"/issues":      `{"data":[{"state":"open"}],"next_cursor":"mas"}`,
		"/proposals":   `{"data":[]}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		body, ok := respuestas[strings.TrimPrefix(r.URL.Path, "/api/v1/projects/o/p")]
		if !ok {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"code":"forbidden","message":"No."}}`)
			return
		}
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "proyecto", "ver", "o/p")
	if code != salidaBien {
		t.Fatalf("%d %s", code, errs)
	}
	for _, quiero := range []string{"o/p  private [privado]  tu rol: developer  Tienda", "Tronco @9, rojo. Último verde: @7", "Hay un incidente abierto",
		"Entrar cambios ahora: no", "Fuera de horario.", "Revisión exigida por las reglas", "Guía en la raíz: AGENTS.md.",
		"Abiertos: al menos 1 issue", "0 propuestas", "archivo ver o/p <ruta>", "issues o/p.", "Sin datos (se negó o falló): el detalle del incidente, cómo contribuir, los marcadores protegidos, las preguntas."} {
		if !strings.Contains(out, quiero) {
			t.Errorf("falta %q en:\n%s", quiero, out)
		}
	}
	if strings.Contains(out, "main.go") {
		t.Errorf("sobra:\n%s", out)
	}

	code, out, errs = correr(dir, "proyecto", "ver", "o/p", "--json")
	var x map[string]json.RawMessage
	if code != salidaBien || json.Unmarshal([]byte(out), &x) != nil {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	var sin []string
	if x["project"] == nil || x["trunk"] == nil || x["questions"] != nil || json.Unmarshal(x["unread"], &sin) != nil || !slices.Contains(sin, "questions") {
		t.Errorf("json: %s", out)
	}

	// Sin el proyecto no hay resumen.
	if code, _, _ := correr(dir, "proyecto", "ver", "o/otro"); code != salidaPermiso {
		t.Errorf("sin el proyecto: %d", code)
	}
}
