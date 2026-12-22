package proposals

import "testing"

// Ver una propuesta no pasa del fondo de los visitantes, y un cambio pequeño no es un trabajo grande. Que todo quepa en el
// servidor de 768 MB lo comprueba internal/web/pesos_test.go.
func TestLosPesosCabenEnSuParte(t *testing.T) {
	const total = int64(211 << 20)
	if w := viewWeight(0); w > total/5 {
		t.Errorf("ver algo pequeño: %d MiB, los visitantes tienen %d", w>>20, total/5>>20)
	}
	for name, w := range map[string]int64{"leer un cuerpo pequeño": bodyWeight(400, 12<<20, total), "unir tres líneas": changeWeight(400)} {
		if w > total/3 {
			t.Errorf("%s: %d MiB, una cuenta tiene %d", name, w>>20, total/3>>20)
		}
	}
}
