package community

import "testing"

// Lo revertido se enseña pero no suma; las cuatro clases de aporte sí.
func TestLaActividadNoSumaLoRevertido(t *testing.T) {
	a := Activity{Lands: 2, Reverted: 5, Issues: 1, Proposals: 1, Reviews: 3}
	if a.Total() != 7 {
		t.Fatalf("total: %d", a.Total())
	}
}
