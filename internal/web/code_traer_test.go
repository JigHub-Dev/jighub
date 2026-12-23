package web_test

import "testing"

// Desde la historia de otro tronco se trae su versión a principal; la confirmación lee de ese tronco.
func TestTraerArchivoDeOtroTronco(t *testing.T) {
	e := newTrunkEnv(t)
	mustContain(t, "historia en v1", body(e.get(t, "/equipo/jig/historia/a.go?hasta=v1@tip")), "Traer a principal", "/equipo/jig/restaurar/a.go?de=v1@")
	w := e.get(t, "/equipo/jig/restaurar/notas.txt?de=v1@3")
	b := body(w)
	if w.Code != 200 {
		t.Fatalf("traer notas.txt de v1: %d %s", w.Code, b[:min(len(b), 300)])
	}
	mustContain(t, "confirmación", b, `value="v1@3"`, "no está en principal", "solo v1")
	if w := e.get(t, "/equipo/jig/restaurar/notas.txt?de=nohay@1"); w.Code != 404 {
		t.Errorf("un tronco que no existe: %d", w.Code)
	}
}
