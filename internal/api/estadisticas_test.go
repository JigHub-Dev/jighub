package api_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Las estadísticas de un proyecto privado no existen para quien no lo lee; en uno público, las personas y los choques son de
// los miembros.
func TestEstadisticasQuienVeQue(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	who := "carla"
	for _, p := range []store.Project{f.pub, f.priv} {
		if err := f.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: 1, Kind: "land", Agent: "agente", Human: &who, Motive: "m", Folder: "f",
			LandedAt: pgtype.Timestamptz{Time: time.Now().Add(-time.Hour), Valid: true}}); err != nil {
			t.Fatal(err)
		}
		if err := f.q.RecordLandClash(ctx, store.RecordLandClashParams{ProjectID: p.ID, Seq: 1, AtMs: time.Now().UnixMilli(), Agent: "agente", Paths: []string{"a/b.txt"}}); err != nil {
			t.Fatal(err)
		}
	}
	if code, _, _, _ := f.get("/api/v1/projects/acme/cerrado/stats", ""); code != 404 {
		t.Errorf("privado sin token: %d", code)
	}

	code, got, _, _ := f.get("/api/v1/projects/acme/abierto/stats?days=7", "")
	if code != 200 {
		t.Fatalf("público anónimo: %d %v", code, got)
	}
	totals, _ := got["totals"].(map[string]any)
	if totals["entered"] != float64(1) || totals["clashes"] != nil || totals["green"] != nil {
		t.Errorf("anónimo, totales: %v", totals)
	}
	if people, _ := got["people"].([]any); len(people) != 0 {
		t.Errorf("anónimo ve personas: %v", people)
	}

	code, got, _, _ = f.get("/api/v1/projects/acme/abierto/stats?days=7", f.token(t, f.ana, f.ana, authz.ProjectRead))
	if code != 200 {
		t.Fatalf("miembro: %d %v", code, got)
	}
	totals, _ = got["totals"].(map[string]any)
	if people, _ := got["people"].([]any); totals["clashes"] != float64(1) || len(people) != 1 {
		t.Errorf("miembro: totales %v, personas %v", totals, people)
	}
}
