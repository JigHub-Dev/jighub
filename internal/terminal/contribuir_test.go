package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOrdenProyectoSalud(t *testing.T) {
	var vista string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.Method + " " + r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"standards":[{"key":"descripcion","label":"Descripción","done":true},{"key":"guia","label":"Guía para contribuir","done":false,"add_at":"CONTRIBUTING.md","template":"# Guía de partida"},{"key":"temas","label":"Temas","done":false,"setting":true}],"met":1,"total":3}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "proyecto", "salud", "o/p")
	if code != salidaBien || vista != "GET /api/v1/projects/o/p/community-health" {
		t.Fatalf("proyecto salud: %d %q %s %s", code, vista, out, errs)
	}
	for _, want := range []string{"cumple 1 de 3", "tiene  Descripción", "FALTA  Guía para contribuir: se añade en CONTRIBUTING.md (texto de partida: --plantilla guia)", "FALTA  Temas: jh proyecto presentacion o/p --temas tema1,tema2", "jh escribir o/p --base @N"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en %s", want, out)
		}
	}
	if code, out, _ := correr(dir, "proyecto", "salud", "o/p", "--plantilla", "guia"); code != salidaBien || strings.TrimSpace(out) != "# Guía de partida" {
		t.Errorf("plantilla: %d %q", code, out)
	}
	vista = ""
	if code, _, _ := correr(dir, "proyecto", "salud", "o/p", "--plantilla", "licencia"); code != salidaUso || vista != "" {
		t.Errorf("licencia sin decir cuál: %d %q", code, vista)
	}
}

func TestOrdenContribuir(t *testing.T) {
	var vista string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.Method + " " + r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"proposals_who":"abierto","requires_accepted_issue":true,"first_time":true,"welcome":{"path":".jighub/bienvenida.md","text":"Hola."},"files":[{"key":"guia","path":"CONTRIBUTING.md","from":"o/perfil","text":"Prueba antes de entrar.\u001b[31m"}],"templates":[{"template":"arreglo","name":"Arreglo","about":"Un fallo"}],"participation":{"limits":[{"scope":"org","kind":"miembros","until":"2027-01-02T03:04:00Z"}],"you":{"comment":false,"propose":false,"discussion":false,"why":["Solo miembros."]}}}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "contribuir", "o/p")
	if code != salidaBien || vista != "GET /api/v1/projects/o/p/contributing" {
		t.Fatalf("contribuir: %d %q %s %s", code, vista, out, errs)
	}
	for _, want := range []string{"cualquier cuenta", "necesita un issue aceptado", "Guía para contribuir (CONTRIBUTING.md, heredado de o/perfil)", "| Prueba antes de entrar.", "--plantilla arreglo", "Es tu primera contribución", "| Hola.", "de la organización (miembros) hasta 2027-01-02 03:04 UTC", "comentar no", "Solo miembros."} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en %s", want, out)
		}
	}
	if strings.Contains(out, "\x1b") {
		t.Errorf("salida sin filtrar: %q", out)
	}
	vista = ""
	if code, _, _ := correr(dir, "contribuir", ".."); code != salidaUso || vista != "" {
		t.Errorf("proyecto raro: %d %q", code, vista)
	}
}

func TestContribuirDiceComoProponerSinDerivar(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"proposals_who":"abierto","route":"propose","files":[],"templates":[],"participation":{}}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "contribuir", "o/p")
	if code != salidaBien || !strings.Contains(out, "Sin ella: jh propuesta abrir o/p --titulo T") {
		t.Errorf("contribuir sin poder entrar: %d %s %s", code, out, errs)
	}
}
