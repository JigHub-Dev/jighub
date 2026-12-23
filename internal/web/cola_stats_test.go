package web

import (
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/web/vistas/vrevision"
)

func batch(id int64, took int64, outcome string, members ...jigd.BatchMember) jigd.QueueBatch {
	return jigd.QueueBatch{BatchID: id, TookMs: took, Size: len(members), Outcome: outcome, Members: members}
}

func member(agent, outcome string) jigd.BatchMember {
	return jigd.BatchMember{Agent: agent, Task: "tarea de " + agent, Outcome: outcome}
}

// Los números salen de `recent`: limpios (ningún miembro cayó), porcentaje con choque y duración mediana.
func TestQueueStatsFromRecent(t *testing.T) {
	st := queueStats([]jigd.QueueBatch{
		batch(1, 100, "entered", member("a", "entered")),
		batch(2, 900, "entered", member("a", "entered"), member("b", "conflict")), // entró, pero b chocó
		batch(3, 3000, "check_failed", member("c", "check_failed")),
		batch(4, 50, "entered", member("d", "empty")), // ya estaba: cuenta como limpio
	})
	if st.N != 4 || st.Clean != 2 || st.WithClash != 1 || st.ClashPct != 25 {
		t.Errorf("números: %+v", st)
	}
	if st.Median != "500 ms" { // 50, 100, 900, 3000 -> (100+900)/2
		t.Errorf("mediana: %q", st.Median)
	}
	if st := queueStats(nil); st.N != 0 || st.Median != "" {
		t.Errorf("sin lotes no hay números: %+v", st)
	}
	if got := queueStats([]jigd.QueueBatch{batch(1, 1500, "conflict", member("a", "conflict"))}); got.WithClash != 1 || got.ClashPct != 100 || got.Clean != 0 || got.Median != "1,5 s" {
		t.Errorf("un lote entero con choque: %+v", got)
	}
}

func TestQueueViewOrdersWaitersMarksStuckAndKeepsFifty(t *testing.T) {
	stuck := notify.StuckAfter.Milliseconds()
	q := jigd.Queue{
		Running: &jigd.QueueRunning{BatchID: 9, ElapsedMs: stuck + 1, Phase: "check", Members: []jigd.BatchMember{member("a", "")}},
		Waiting: []jigd.QueueWaiting{{Agent: "x", SinceMs: stuck + 5}, {Agent: "y", SinceMs: 4000}},
	}
	for i := 0; i < 60; i++ {
		q.Recent = append(q.Recent, batch(int64(100-i), 10, "entered", member("a", "entered")))
	}
	q.Recent[1] = batch(99, 20, "conflict", member("a", "conflict"))
	v := queueView(q)
	if v.Running == nil || !v.Running.Stuck || v.Running.Count != 1 {
		t.Errorf("lote en curso: %+v", v.Running)
	}
	if len(v.Waiting) != 2 || v.Waiting[0].Pos != 1 || !v.Waiting[0].Stuck || v.Waiting[1].Pos != 2 || v.Waiting[1].Stuck || v.Waiting[1].Waited != "4,0 s" {
		t.Errorf("espera: %+v", v.Waiting)
	}
	if len(v.Batches) != 50 || v.Stats.N != 50 {
		t.Fatalf("la cola enseña los últimos 50 lotes: %d, números sobre %d", len(v.Batches), v.Stats.N)
	}
	if v.Batches[0].Anchor != "lote-100" || !v.Batches[0].Clean || v.Batches[0].Problems != nil {
		t.Errorf("lote limpio: %+v", v.Batches[0])
	}
	b := v.Batches[1]
	if b.Clean || len(b.Problems) != 1 || b.Problems[0].Outcome != "conflict" || b.Problems[0].Why == "" || b.Problems[0].Task != "tarea de a" {
		t.Errorf("lote con choque: %+v", b)
	}
	if vrevision.FmtMs(-5) != "0 ms" || vrevision.FmtMs(999) != "999 ms" || vrevision.FmtMs(1000) != "1,0 s" || vrevision.FmtMs(61000) != "1 min" {
		t.Errorf("fmtMs: %q %q %q %q", vrevision.FmtMs(-5), vrevision.FmtMs(999), vrevision.FmtMs(1000), vrevision.FmtMs(61000))
	}
}

// Un lote rechazado entero, sin miembros, no queda mudo en la tabla.
func TestQueueViewExplainsAWholeBatchRefused(t *testing.T) {
	v := queueView(jigd.Queue{Recent: []jigd.QueueBatch{{BatchID: 5, Outcome: "refused", Size: 1}}})
	if len(v.Batches) != 1 || len(v.Batches[0].Problems) != 1 || v.Batches[0].Problems[0].Why == "" {
		t.Errorf("lote rechazado: %+v", v.Batches)
	}
}
