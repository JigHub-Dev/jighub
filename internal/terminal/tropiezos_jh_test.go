package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"jighub/internal/terminalid"
)

// Cerrar un padre con tareas abiertas lo dice: la API lo manda en warnings.
func TestIssueCerrarEnseñaElAviso(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"number":3,"state":"closed","warnings":["El issue tiene 2 sub-issues abiertos."]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "issue", "cerrar", "o/p", "3")
	if code != salidaBien || !strings.Contains(out, "Aviso: El issue tiene 2 sub-issues abiertos.") {
		t.Errorf("cerrar: %d %q %s", code, out, errs)
	}
}

// Sin --incluir, las tres búsquedas de siempre; con él, además las que se piden.
func TestTriajeIncluir(t *testing.T) {
	var vistas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vistas = append(vistas, r.URL.Query().Get("q"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[]}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "triaje", "o/p", "--incluir", "sin-hito, sin-responsable")
	if code != salidaBien || len(vistas) != 5 || !strings.Contains(out, "Sin responsable:") || !strings.Contains(out, "Sin hito:") ||
		!slices.Contains(vistas, "is:open sin:responsable orden:antiguos") || !slices.Contains(vistas, "is:open sin:hito orden:antiguos") {
		t.Errorf("con las dos: %d %q %q %s", code, vistas, out, errs)
	}
	vistas = nil
	if code, out, _ := correr(dir, "triaje", "o/p"); code != salidaBien || len(vistas) != 3 || strings.Contains(out, "Sin hito:") {
		t.Errorf("sin --incluir: %d %q %q", code, vistas, out)
	}
	vistas = nil
	if code, _, _ := correr(dir, "triaje", "o/p", "--incluir", "sin-tipo"); code != salidaUso || len(vistas) != 0 {
		t.Errorf("una que no hay: %d %q", code, vistas)
	}
}

// En una carpeta de jig, también el triaje, los criterios, el reparto, el lote y la cola sacan el proyecto de ella.
func TestMasOrdenesDeducenElProyectoDeLaCarpeta(t *testing.T) {
	v := nuevoVinculado(t, unoVinculado)
	cfg, dir := conSesion(t, v.url), carpetaDeJig(t)
	escribir(t, filepath.Join(dir, "tareas.json"), []byte(`{"tasks":[{"id":"a","title":"Una"}]}`), 0o644)
	for _, args := range [][]string{
		{"triaje"},
		{"issue", "criterios", "3"},
		{"issue", "marcar", "3", "1"},
		{"issue", "repartir", "3", filepath.Join(dir, "tareas.json")},
		{"issue", "lote", "1,2", "cerrar"},
		{"cola", "tomar"},
		{"cola", "renovar", "3"},
	} {
		_, _, errs := enCarpeta(cfg, dir, args...)
		if pedidos := v.visto(); !slices.ContainsFunc(pedidos, func(p string) bool { return strings.Contains(p, " /api/v1/projects/acme/api/") }) {
			t.Errorf("%v: %q %s", args, pedidos, errs)
		}
	}
}

func TestLaAyudaExplicaTriajeCasillaYPorHacer(t *testing.T) {
	for _, c := range []struct{ orden, quiero string }{
		{"issue padre", "project.land"},
		{"triaje", "project.land"},
		{"que-puedo", "project.land"},
		{"issue casilla", "issue marcar"},
		{"issue marcar", "issue casilla"},
		{"por-hacer", "retomar"},
		{"issue cerrar", "not_planned (descartado"},
		{"issue clasificar", "todo (por hacer)"},
	} {
		code, out, errs := correr(t.TempDir(), append([]string{"ayuda"}, strings.Fields(c.orden)...)...)
		if code != salidaBien || !strings.Contains(out, c.quiero) {
			t.Errorf("%s ayuda %s: %d %q %s", terminalid.Nombre, c.orden, code, out, errs)
		}
	}
}
