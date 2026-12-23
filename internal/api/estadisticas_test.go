package api_test

import (
	"context"
	"net/http/httptest"
	"strings"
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

	// Pedir otro tronco de un proyecto que no se lee sigue siendo un 404.
	if code, _, _, _ := f.get("/api/v1/projects/acme/cerrado/stats?trunk=v1", ""); code != 404 {
		t.Errorf("privado, otro tronco: %d", code)
	}

	// El CSV tiene los mismos permisos y no da más que la respuesta JSON.
	if code, _, _, _ := f.get("/api/v1/projects/acme/cerrado/stats?format=csv", ""); code != 404 {
		t.Errorf("csv privado sin token: %d", code)
	}
	bajar := func(token string) (int, string) {
		req := httptest.NewRequest("GET", "/api/v1/projects/acme/abierto/stats?days=7&format=csv", nil)
		req.RemoteAddr = "198.51.100.3:5555"
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	code, raw := bajar("")
	if code != 200 || !strings.Contains(raw, "agente,agente,1,") || strings.Contains(raw, "persona,") {
		t.Errorf("csv anónimo: %d %s", code, raw)
	}
	_, raw = bajar(f.token(t, f.ana, f.ana, authz.ProjectRead))
	if !strings.Contains(raw, "persona,carla,1,") {
		t.Errorf("csv de miembro: %s", raw)
	}
}
