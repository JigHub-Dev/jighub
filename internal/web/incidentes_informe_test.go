package web_test

import (
	"strings"
	"testing"
)

// El informe se descarga desde la página del incidente; sin acceso al proyecto no sale nada.
func TestIncidentReportDownload(t *testing.T) {
	e := newIncidentesEnv(t)
	if w := e.get(t, "/equipo/jig/incidentes/2/informe"); w.Code == 200 || strings.Contains(w.Body.String(), "cobro") {
		t.Errorf("sin sesión: %d", w.Code)
	}
	e.login(t)
	mustContain(t, "incidente", body(e.get(t, "/equipo/jig/incidentes/2")), `href="/equipo/jig/incidentes/2/informe"`)
	w := e.get(t, "/equipo/jig/incidentes/2/informe")
	if w.Code != 200 || !strings.Contains(w.Header().Get("Content-Disposition"), "incidente-jig-2.md") {
		t.Fatalf("descarga: %d %v", w.Code, w.Header())
	}
	mustContain(t, "informe", body(w), "# Incidente #2 de equipo/jig", "## Línea de tiempo", "INICIO DEL TEXTO AJENO")
	if w := e.get(t, "/equipo/jig/incidentes/99/informe"); w.Code != 404 {
		t.Errorf("incidente que no existe: %d", w.Code)
	}
}
