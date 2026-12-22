package issues_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/issues"
)

func TestBulkQueue(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	for k := range 4 {
		if _, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: fmt.Sprintf("Tarea %d", k+1)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.svc.Close(ctx, e.cp, 4, ana, issues.Resolved, 0); err != nil {
		t.Fatal(err)
	}
	all := []int{1, 2, 3, 4}

	// Un agente no llena la cola, ni siquiera con varios a la vez.
	robot := conv.Actor{Kind: "agent", UserID: &e.bot.ID, Name: "robot"}
	res := e.svc.Bulk(ctx, e.cp, all, robot, issues.BulkAction{Do: "queue"})
	if len(res.Done) != 0 || !errors.Is(res.Errs[1], issues.ErrQueuePerson) {
		t.Fatalf("un agente: %+v", res)
	}

	res = e.svc.Bulk(ctx, e.cp, all, ana, issues.BulkAction{Do: "queue", Value: "alta"})
	if len(res.Done) != 3 || len(res.Skipped) != 1 || len(res.Failed) != 0 {
		t.Fatalf("poner: %+v", res) // el cerrado se salta
	}
	if res = e.svc.Bulk(ctx, e.cp, []int{1, 2}, ana, issues.BulkAction{Do: "queue", Value: "alta"}); len(res.Skipped) != 2 {
		t.Fatalf("repetir: %+v", res)
	}

	// El texto de #2 cambió: en lote no se da por visto.
	if _, err := e.pool.Exec(ctx, "UPDATE issues SET title = 'Otra cosa' WHERE project_id = $1 AND number = 2", e.proj.ID); err != nil {
		t.Fatal(err)
	}
	res = e.svc.Bulk(ctx, e.cp, []int{1, 2}, ana, issues.BulkAction{Do: "queue", Value: "baja"})
	if len(res.Done) != 1 || !errors.Is(res.Errs[2], issues.ErrQueueChanged) {
		t.Fatalf("texto cambiado: %+v", res)
	}

	res = e.svc.Bulk(ctx, e.cp, all, ana, issues.BulkAction{Do: "dequeue"})
	if len(res.Done) != 3 || len(res.Skipped) != 1 || len(res.Failed) != 0 {
		t.Fatalf("sacar: %+v", res) // #4 no estaba
	}
	items, err := e.svc.Queue(ctx, e.cp)
	if err != nil || len(items) != 0 {
		t.Fatalf("queda en la cola: %v %+v", err, items)
	}
}
