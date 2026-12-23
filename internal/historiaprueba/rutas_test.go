package historiaprueba

import (
	"slices"
	"testing"

	"jighub/internal/jigd"
)

// Cuentan las reversiones con pruebas y los responsables de incidentes no descartados, una vez por cambio; luego, solo lo que
// tocó la ruta.
func TestAtribucionesYRotas(t *testing.T) {
	v := jigd.VerifyFull{
		Reverts:  []jigd.Revert{{Tx: 5, RevertTx: 6, Tests: []string{"a", "b"}, TimeMs: 3000}, {Tx: 7, RevertTx: 8}},
		Incident: &jigd.Incident{Tests: []string{"b"}, OpenedMs: 5000, Responsible: &jigd.Responsible{Tx: 9}},
		History: []jigd.IncidentHistory{
			{Incident: jigd.Incident{Tests: []string{"c"}, OpenedMs: 1000, Responsible: &jigd.Responsible{Tx: 5}}},
			{Incident: jigd.Incident{Tests: []string{"d"}, Responsible: &jigd.Responsible{Tx: 4}}, Dismissed: &jigd.Dismissal{}},
		},
	}
	all := Atribuciones(v)
	if len(all) != 2 || all[0].Tx != 9 || all[0].Revertido || all[1].Tx != 5 || !all[1].Revertido {
		t.Fatalf("atribuciones: %+v", all)
	}
	changes, tests := Rotas(all, []uint64{5, 9})
	if len(changes) != 2 || len(tests) != 2 || tests[0].Test != "b" || !slices.Equal(tests[0].Cambios, []uint64{9, 5}) || tests[1].Test != "a" {
		t.Errorf("rotas: %+v %+v", changes, tests)
	}
	if changes, tests := Rotas(all, []uint64{1}); len(changes)+len(tests) != 0 {
		t.Errorf("sin cambios de la ruta: %+v %+v", changes, tests)
	}
}
