package estadisticas

import (
	"testing"
	"time"
)

// De las entradas solo cuentan los lands del rango; lo revertido se marca y la persona declarada es cosa de miembros.
func TestReunir(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	who, of := "carla", int64(2)
	entradas := []entrada{
		{Tx: 4, Kind: "revert", OfTx: &of, At: now},
		{Tx: 3, Kind: "import", At: now},
		{Tx: 2, Kind: "land", Agent: "ana", Human: &who, At: now},
		{Tx: 1, Kind: "land", Agent: "ana", At: now.AddDate(0, 0, -40)},
	}
	c := Cifras{Desde: Desde(now, 7)}
	cambios, txs := c.reunir(entradas)
	if len(cambios) != 1 || len(txs) != 1 || !cambios[0].Revertido || cambios[0].Persona != "" || len(c.PorDia) != 1 {
		t.Errorf("no miembro: %+v %v %v", cambios, txs, c.PorDia)
	}
	c = Cifras{Desde: Desde(now, 7), Miembro: true, Tronco: "version/1"}
	cambios, _ = c.reunir(entradas)
	if cambios[0].Persona != "carla" {
		t.Errorf("miembro: %+v", cambios)
	}
	firmar(cambios, 2, "ana")
	if cambios[0].Persona != "@ana" || c.ConChoques() || c.Sufijo() != "-version~1" {
		t.Errorf("tronco: %+v %v %q", cambios, c.ConChoques(), c.Sufijo())
	}
}
