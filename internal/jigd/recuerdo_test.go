package jigd

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
)

// Sin cambios en el diario no se vuelve a preguntar; con otra marca, sin marca, en otro tronco o con un lote en marcha, sí.
func TestAskedAgainOnlyWhenTheDiaryMoved(t *testing.T) {
	var verify, queue atomic.Int32
	var running atomic.Bool
	c := fakeJigd(t, func(op string, _ map[string]any) (any, *Error) {
		switch op {
		case "verify_status":
			verify.Add(1)
		case "queue":
			queue.Add(1)
			if running.Load() {
				return map[string]any{"running": map[string]any{"batch_id": 1}}, nil
			}
		}
		return map[string]any{}, nil
	})
	ctx, one := context.Background(), DiaryMark{Epoch: "e", Seq: 1}
	ask := func(ctx context.Context, project string, mark DiaryMark, want int32) {
		t.Helper()
		if _, err := c.VerifyFullAt(ctx, project, mark); err != nil {
			t.Fatal(err)
		}
		if got := verify.Load(); got != want {
			t.Errorf("%s en %v: %d preguntas, quería %d", project, mark, got, want)
		}
	}
	ask(ctx, "a", one, 1)
	ask(ctx, "a", one, 1)
	ask(ctx, "b", one, 2)
	ask(ctx, "a", DiaryMark{Epoch: "e", Seq: 2}, 3)
	ask(ctx, "a", DiaryMark{Epoch: "f", Seq: 2}, 4)
	ask(ctx, "a", DiaryMark{}, 5)
	ask(WithTrunk(ctx, "otro"), "a", DiaryMark{Epoch: "f", Seq: 2}, 6)

	running.Store(true)
	for _, want := range []int32{1, 2} {
		if _, err := c.QueueAt(ctx, "a", one); err != nil {
			t.Fatal(err)
		}
		if got := queue.Load(); got != want {
			t.Errorf("con un lote en marcha: %d preguntas, quería %d", got, want)
		}
	}
	running.Store(false)
	for range 2 {
		if _, err := c.QueueAt(ctx, "a", one); err != nil {
			t.Fatal(err)
		}
	}
	if got := queue.Load(); got != 3 {
		t.Errorf("cola quieta: %d preguntas, quería 3", got)
	}
}

// Lo guardado no pasa de su tope, haya los proyectos que haya, y uno desmesurado no se guarda.
func TestKeptAnswersStayUnderTheCap(t *testing.T) {
	r := &recall[string]{limit: 16 << 10}
	for i := range 2000 {
		r.keep(fmt.Sprintf("p%d", i), kept[string]{v: strings.Repeat("x", 100)})
		r.keep(fmt.Sprintf("p%d", i/2), kept[string]{v: strings.Repeat("y", 300)}) // cambia uno ya guardado
	}
	sum := 0
	for _, e := range r.m {
		sum += e.size
	}
	if len(r.m) == 0 || r.bytes != sum || sum > r.limit {
		t.Errorf("%d entradas, %d bytes contados, %d reales, tope %d", len(r.m), r.bytes, sum, r.limit)
	}
	r.keep("p0", kept[string]{v: strings.Repeat("z", r.limit/4)})
	if _, ok := r.m["p0"]; ok {
		t.Error("guardó una respuesta mayor que la octava parte del tope")
	}
}
