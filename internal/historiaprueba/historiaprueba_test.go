package historiaprueba

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"jighub/internal/jigd"
)

type jigFalso struct {
	runs  jigd.Runs
	tests map[uint64]jigd.Coverage
	asked []uint64
}

func (j *jigFalso) Runs(context.Context, string, int, uint64) (jigd.Runs, error) { return j.runs, nil }

func (j *jigFalso) Tests(_ context.Context, _ string, tx uint64) (jigd.Coverage, error) {
	j.asked = append(j.asked, tx)
	return j.tests[tx], nil
}

func corrida(id, tip uint64, ok bool) jigd.Run {
	return jigd.Run{RunID: id, Tip: tip, OK: ok, FinishedMs: int64(1797865000000 + id*1000), Covers: jigd.RunCovers{From: 11, To: tip}}
}

func cobertura(run uint64, fails ...jigd.TestFailure) jigd.Coverage {
	return jigd.Coverage{Position: "after_green", FailedIn: &jigd.Run{RunID: run}, Failures: fails}
}

// La racha son las rojas posteriores al último verde; lo de antes no se pide, y cada punta se pide una vez.
func TestRachaDesdeElUltimoVerde(t *testing.T) {
	j := &jigFalso{
		runs: jigd.Runs{Kept: 6, Runs: []jigd.Run{corrida(6, 14, false), corrida(5, 13, false), corrida(4, 13, false), corrida(3, 12, false), corrida(2, 10, true), corrida(1, 9, false)}},
		tests: map[uint64]jigd.Coverage{
			12: cobertura(3, jigd.TestFailure{Test: "TestOtra", Package: "pkg"}),
			13: cobertura(4, jigd.TestFailure{Test: "TestLogin", Package: "pkg", File: "pkg/login_test.go", Line: 7}),
			14: cobertura(6, jigd.TestFailure{Test: "TestLogin", Package: "pkg", Flaky: true}),
		},
	}
	r, err := LeerRacha(context.Background(), j, "p")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(j.asked, []uint64{12, 13, 14}) || r.Verde != 10 || len(r.Rojas) != 4 || r.UltimaCorrida != 6 {
		t.Fatalf("racha: pidió %v, verde %d, %d rojas", j.asked, r.Verde, len(r.Rojas))
	}
	h := Armar("TestLogin", jigd.VerifyFull{Enabled: true}, r)
	// La corrida 5 repite punta con la 4: jig no deja ver sus pruebas. La 6 pasó al repetir.
	if h.Sabidas != 3 || h.Vieron != 2 || h.Reintentadas != 1 || h.Primera == nil || h.Primera.Corrida != 4 || h.Reciente.Corrida != 4 {
		t.Fatalf("vistas: %+v", h)
	}
	if h.Estado != EnRacha || h.Desde != 11 || !slices.Equal(h.Nombres, []string{"pkg::TestLogin"}) {
		t.Errorf("estado %q desde %d nombres %v", h.Estado, h.Desde, h.Nombres)
	}
	if !strings.Contains(strings.Join(h.Limites(), "\n"), "De 4 corridas rojas desde el último verde, jig deja ver las pruebas de 3.") {
		t.Errorf("límites: %v", h.Limites())
	}
}

// Sin nada que la nombre no se dice que no haya fallado: se dice que no consta y qué falta.
func TestPruebaQueNoConsta(t *testing.T) {
	h := Armar("TestNada", jigd.VerifyFull{Enabled: true, TestHistory: []jigd.TestHistory{{Test: "pkg::TestNadaMas", Fails: 1}}}, Racha{})
	if h.Estado != NoConsta || h.Cuenta != nil || len(h.Nombres) != 0 || len(h.Limites()) < 3 {
		t.Errorf("no consta: %+v", h)
	}
}

// Reversiones, incidentes, reintentos y sospechas que la nombran; el incidente abierto la deja fallando.
func TestLoQueNombraALaPrueba(t *testing.T) {
	v := jigd.VerifyFull{Enabled: true,
		Flaky:       json.RawMessage(`[{"tip":9,"tests":["pkg::TestLogin"],"time_ms":1797000000000}]`),
		Reverts:     []jigd.Revert{{Tx: 5, RevertTx: 6, Tests: []string{"pkg::TestLogin"}, TimeMs: 1797000100000}, {Tx: 7, RevertTx: 8, Tests: []string{"pkg::TestOtra"}}},
		Incident:    &jigd.Incident{ID: 3, Green: 10, Suspects: []uint64{12, 11}, Tests: []string{"pkg::TestLogin"}, OpenedMs: 1797000300000},
		History:     []jigd.IncidentHistory{{Incident: jigd.Incident{ID: 2, Tests: []string{"pkg::TestLogin"}}, ClosedMs: 1797000200000}},
		Held:        []jigd.Held{{Tx: 4, Tests: []string{"pkg::TestLogin"}}},
		TestHistory: []jigd.TestHistory{{Test: "a::TestLogin", Fails: 1}, {Test: "pkg::TestLogin", Fails: 4, Consecutive: 2, LastMs: 1797000300000}},
	}
	h := Armar("pkg::TestLogin", v, Racha{})
	if h.Estado != Falla || h.Desde != 11 || h.Cuenta == nil || h.Cuenta.Fails != 4 || len(h.Reversiones) != 1 || len(h.Incidentes) != 2 ||
		!h.Incidentes[0].Sigue || len(h.Reintentos) != 1 || len(h.Retenidas) != 1 || h.Ultima.UnixMilli() != 1797000300000 {
		t.Fatalf("historia: %+v", h)
	}
	// Sin el paquete casan las dos y ninguna cuenta es «la» suya.
	if both := Armar("TestLogin", v, Racha{}); both.Cuenta != nil || len(both.Nombres) != 2 {
		t.Errorf("sin paquete: %v %+v", both.Nombres, both.Cuenta)
	}
	notices := []jigd.RepairNotice{{ID: "B1", Tests: []string{"pkg::TestLogin"}}, {ID: "B2", Tests: []string{"pkg::TestOtra"}}}
	if got := Reparaciones(notices, "TestLogin"); len(got) != 1 || got[0].ID != "B1" {
		t.Errorf("reparaciones: %v", got)
	}
}
