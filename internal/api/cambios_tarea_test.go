package api_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
)

func TestChangesByTask(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	for i, task := range []string{"Arreglar el Login", "otra cosa", "login: pruebas", ""} {
		tx := int64(i + 1)
		if err := f.q.UpsertTrunkRecord(context.Background(), store.UpsertTrunkRecordParams{ProjectID: f.pub.ID, Tx: tx, Parent: tx - 1, Kind: "land", Agent: "claude-ana", Motive: "cambio", Task: task, Files: 1, LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
	code, o, arr, _ := f.get("/api/v1/projects/acme/abierto/changes?task=login", "")
	if code != 200 || len(arr) != 2 || arr[0].(map[string]any)["tx"] != float64(3) || arr[1].(map[string]any)["tx"] != float64(1) {
		t.Fatalf("por tarea: %d %v %v", code, o, arr)
	}
}
