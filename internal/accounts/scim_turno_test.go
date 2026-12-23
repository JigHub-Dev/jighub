package accounts

import "testing"

// Con el pool por omisión caben dos organizaciones cambiando grupos a la vez, y con uno pequeño sigue habiendo un hueco. Nunca
// pasa de la mitad de los cerrojos de turno (un cuarto del pool, dos como poco: package candado).
func TestScimHuecosDeTurnoSegunElPool(t *testing.T) {
	for conns, want := range map[int32]int{4: 1, 10: 1, 24: 2, 48: 4} {
		got := scimSlots(conns)
		if got != want {
			t.Errorf("pool %d: %d huecos, se esperaban %d", conns, got, want)
		}
		if turns := max(2, int(conns)/4); got > turns/2 {
			t.Errorf("pool %d: %d huecos dejan sin sitio a unir y subir (%d cerrojos de turno)", conns, got, turns)
		}
	}
}
