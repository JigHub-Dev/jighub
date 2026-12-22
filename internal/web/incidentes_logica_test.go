package web

import (
	"testing"

	"jighub/internal/jigd"
)

func ptrU64(n uint64) *uint64 { return &n }

func ptrI64(n int64) *int64 { return &n }

func TestRevertOfByIncident(t *testing.T) {
	rvs := []jigd.Revert{{Tx: 10, RevertTx: 11}, {Tx: 20, RevertTx: 21, IncidentID: ptrI64(2)}}
	if rv := revertOf(rvs, 2, nil); rv == nil || rv.Tx != 20 {
		t.Fatalf("por incident_id: %+v", rv)
	}
	// Una reversión sin incidente no es de ninguno.
	if rv := revertOf(rvs, 3, nil); rv != nil {
		t.Fatalf("no es suya: %+v", rv)
	}
	// jig ya no la guarda en su lista: queda su @N.
	if rv := revertOf(rvs, 3, ptrU64(31)); rv == nil || rv.RevertTx != 31 || rv.Tx != 0 {
		t.Fatalf("por revert_tx: %+v", rv)
	}
}

func TestIncidentRowsAndSummary(t *testing.T) {
	const min = 60_000
	now := int64(10_000 * min)
	v := jigd.VerifyFull{
		Incident: &jigd.Incident{ID: 4, Reason: "tests_failed", OpenedMs: now - 5*min, Suspects: []uint64{9, 8}},
		History: []jigd.IncidentHistory{
			{Incident: jigd.Incident{ID: 3, Reason: "tests_failed", OpenedMs: now - 100*min, Responsible: &jigd.Responsible{Tx: 6, Agent: "ana"}}, ClosedMs: now - 70*min, ClosedBy: ptrU64(7)},
			{Incident: jigd.Incident{ID: 2, Reason: "no_baseline", OpenedMs: now - 300*min}},
			{Incident: jigd.Incident{ID: 1, Reason: "tests_failed", OpenedMs: now - 500*min}, ClosedMs: now - 480*min, ClosedBy: ptrU64(5)},
			{Incident: jigd.Incident{ID: 4, Reason: "tests_failed", OpenedMs: now - 5*min}}, // el abierto también puede venir en la historia: no se duplica
		},
		Reverts: []jigd.Revert{{Tx: 6, RevertTx: 7, TimeMs: now - 71*min, IncidentID: ptrI64(3)}},
	}
	rows := incidentRows(v, now)
	if len(rows) != 4 {
		t.Fatalf("filas: %d, quiero 4 (sin duplicar el abierto)", len(rows))
	}
	for i, id := range []int64{4, 3, 2, 1} {
		if rows[i].ID != id {
			t.Fatalf("orden: fila %d es #%d, quiero #%d", i, rows[i].ID, id)
		}
	}
	if !rows[0].Open || len(rows[0].data.Suspects) != 2 || rows[0].Length != "5 min" {
		t.Errorf("abierto: %+v", rows[0])
	}
	if rows[1].Revert == nil || rows[1].Revert.Tx != 6 || rows[1].Culprit == nil || rows[1].ClosedBy != 7 || rows[1].Length != "30 min" {
		t.Errorf("cerrado por reversión: %+v", rows[1])
	}
	if rows[2].Ms != -1 || rows[2].Revert != nil || rows[2].Length != "sin dato" || rows[2].Culprit != nil {
		t.Errorf("cerrado sin hora: %+v", rows[2])
	}
	if rows[3].Revert != nil || rows[3].Length != "20 min" {
		t.Errorf("cerrado sin reversión: %+v", rows[3])
	}
	sm := summarize(rows)
	if sm.Total != 4 || sm.Open != 1 || sm.Closed != 3 || sm.Reverted != 1 || sm.NoClose != 1 {
		t.Errorf("resumen: %+v", sm)
	}
	// Tiempo medio entre los que se cerraron con hora: (30 + 20) / 2 = 25 min; el sin hora no cuenta.
	if sm.MTTR != "25 min" || sm.Longest != "30 min" {
		t.Errorf("recuperación: media %q, más largo %q", sm.MTTR, sm.Longest)
	}
	if got := summarize(nil); got.MTTR != "" || got.Total != 0 {
		t.Errorf("sin incidentes: %+v", got)
	}
}
