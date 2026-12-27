package estadisticas

import (
	"testing"
	"time"
)

func TestMedirPie(t *testing.T) {
	now := time.Date(2026, 6, 30, 12, 0, 0, 0, time.UTC)
	hace := func(dias int) time.Time { return now.AddDate(0, 0, -dias) }
	cambios := []CambioPie{
		{Tx: 1, Agente: "bot", En: hace(60), Tokens: 90},   // sigue en pie
		{Tx: 2, Agente: "bot", En: hace(60)},               // revertido al día 3
		{Tx: 3, Agente: "bot", En: hace(60)},               // revertido al día 10: a los 7 estaba
		{Tx: 4, Agente: "bot", En: hace(60)},               // revertido al día 4 y devuelto al día 6
		{Tx: 10, Agente: "bot", En: hace(8), Tokens: 1000}, // solo cumplió los 7
		{Tx: 11, Agente: "bot", En: hace(1)},               // todavía ninguno
	}
	vueltas := []VueltaPie{ // la más nueva primero
		{Tx: 8, DeTx: 3, En: hace(50)},
		{Tx: 7, DeTx: 6, En: hace(54)},
		{Tx: 6, DeTx: 4, En: hace(56)},
		{Tx: 5, DeTx: 2, En: hace(57)},
	}
	got := MedirPie(cambios, vueltas, map[string]int64{"bot": 500, "solo-gasto": 7}, now)
	if len(got) != 2 || got[0].Nombre != "bot" || got[1].Nombre != "solo-gasto" {
		t.Fatalf("agentes: %+v", got)
	}
	b := got[0]
	if b.Cambios != 6 || b.Tokens != 500 {
		t.Errorf("cambios y gasto: %+v", b)
	}
	// El gasto va solo con los cambios que ya cumplieron ese plazo.
	if (b.A7 != PlazoPie{Medidos: 5, EnPie: 4, Declarados: 2, DeclaradosEnPie: 2, Tokens: 1090}) {
		t.Errorf("a los 7 días: %+v", b.A7)
	}
	if (b.A30 != PlazoPie{Medidos: 4, EnPie: 2, Declarados: 1, DeclaradosEnPie: 1, Tokens: 90}) {
		t.Errorf("a los 30 días: %+v", b.A30)
	}
	todo := PlazoPie{Medidos: 30, EnPie: 20, Declarados: PocosDatos, DeclaradosEnPie: 4, Tokens: 90}
	if todo.PorEnPie() != 22 || b.A30.PorEnPie() != 0 {
		t.Error("gasto por cambio en pie: sale de los cambios con gasto declarado")
	}
	if (PlazoPie{Medidos: 30, EnPie: 20, Declarados: PocosDatos - 1, DeclaradosEnPie: 4, Tokens: 90}).PorEnPie() != 0 {
		t.Error("gasto por cambio en pie: con pocos cambios declarados no se compara")
	}
	if !b.A7.Pocos() || (PlazoPie{Medidos: PocosDatos}).Pocos() {
		t.Error("el aviso de pocos datos no sale donde toca")
	}
}
