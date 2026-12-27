package live

import "testing"

func TestDestinoDeReparo(t *testing.T) {
	const cambio = "/equipo/jig/cambio/2"
	href, cuerpo := destinoDeReparo(cambio, "Con reparos: https://ejemplo.test"+cambio+"/revision#rev-abc")
	if href != cambio+"/revision#rev-abc" || cuerpo != "" {
		t.Errorf("revisión de jighub: %q %q", href, cuerpo)
	}
	// Lo que alguien escribe en jig se enseña entero, aunque cite la revisión.
	texto := "ojo, ver https://ejemplo.test" + cambio + "/revision#rev-abc antes de seguir"
	if href, cuerpo := destinoDeReparo(cambio, texto); href != cambio || cuerpo != texto {
		t.Errorf("texto libre: %q %q", href, cuerpo)
	}
}
