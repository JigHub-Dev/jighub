package terminal

import "testing"

// La ayuda de la instalación y la de las órdenes son dos cosas: cada una con su nombre, y ninguna pisa a la otra.
func TestOrdenesDeDocumentacion(t *testing.T) {
	todas := ordenes()
	for _, ruta := range []string{"documentacion", "documentacion buscar", "documentacion ver", "documentacion novedades"} {
		if _, ok := buscarOrden(todas, ruta); !ok {
			t.Errorf("falta %q", ruta)
		}
	}
	if code, _, _ := correr(t.TempDir(), "documentacion", "ver", "../x"); code != salidaUso {
		t.Errorf("un nombre que no es de página: %d", code)
	}
	if code, _, _ := correr(t.TempDir(), "documentacion", "buscar", " "); code != salidaUso {
		t.Errorf("búsqueda vacía: %d", code)
	}
}
