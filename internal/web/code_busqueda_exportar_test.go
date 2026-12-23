package web_test

import (
	"strings"
	"testing"
)

// Una búsqueda se puede enlazar en su @N y descargar entera en CSV.
func TestBusquedaEnlaceYCSV(t *testing.T) {
	e := newBusqEnv(t, busqRepo(0))
	b := body(e.get(t, B+"&q=aguja"))
	mustContain(t, "enlaces", b, "Enlace permanente a esta búsqueda", "en=%402", "formato=csv")

	w := e.get(t, B+"&q=aguja&formato=csv")
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/csv") {
		t.Fatalf("csv: %d %v", w.Code, w.Header())
	}
	out := w.Body.String()
	if got := strings.Count(out, "agujas/f"); got != 90 { // 45 filas: el archivo y su dirección
		t.Errorf("filas: %d", got)
	}
	mustContain(t, "csv", out, "archivo,linea,texto,direccion", "agujas/f44.txt,1,", "/equipo/jig/archivo/@2/agujas/f00.txt#L1")

	if w := e.get(t, B+"&formato=csv"); w.Code != 400 {
		t.Errorf("sin consulta: %d", w.Code)
	}
}

// Desde la búsqueda de un proyecto se puede pedir aviso, ceñido a él y solo mirando la punta.
func TestBusquedaDeProyectoSeGuarda(t *testing.T) {
	e := newBusqEnv(t, busqRepo(0))
	mustContain(t, "guardar", body(e.get(t, B+"&q=TODO")), "Avisarme si aparece algo nuevo aquí", `name="q" value="proyecto:equipo/jig TODO"`)
	notContain(t, "en un @N viejo", body(e.get(t, B+"&q=TODO&en=1")), "Avisarme si aparece")
}
