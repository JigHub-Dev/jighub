package api_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/api"
	"jighub/internal/autoria"
	"jighub/internal/community"
	"jighub/internal/store"
)

// Quién contribuye a un proyecto privado no existe para quien no lo lee; en uno público sale sin cuenta.
func TestContribuyentesQuienVeQue(t *testing.T) {
	f := setup(t)
	f.a.SetCommunity(api.CommunityTools{Com: community.New(f.pool, f.q)})
	ctx := context.Background()
	for _, p := range []store.Project{f.pub, f.priv} {
		if err := f.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: 1, Kind: "land", Agent: "ana", Motive: "m", Folder: "f",
			LandedAt: pgtype.Timestamptz{Time: time.Now().Add(-time.Hour), Valid: true}}); err != nil {
			t.Fatal(err)
		}
		if err := autoria.Registrar(ctx, f.q, p.ID, 1, f.ana.ID, uuid.Nil); err != nil {
			t.Fatal(err)
		}
	}
	if code, _, _, _ := f.get("/api/v1/projects/acme/cerrado/contributors", ""); code != 404 {
		t.Errorf("privado sin token: %d", code)
	}
	code, got, _, _ := f.get("/api/v1/projects/acme/abierto/contributors?days=30", "")
	if code != 200 {
		t.Fatalf("público anónimo: %d %v", code, got)
	}
	people, _ := got["people"].([]any)
	if len(people) != 1 || got["days"] != float64(30) || got["unlinked_changes"] != nil {
		t.Errorf("anónimo: %v", got)
	}
}

// El resumen de un privado no existe para quien no lo lee, y un periodo imposible se dice.
func TestResumenDelPeriodoQuienVeQue(t *testing.T) {
	f := setup(t)
	f.a.SetCommunity(api.CommunityTools{Com: community.New(f.pool, f.q)})
	if code, _, _, _ := f.get("/api/v1/projects/acme/cerrado/pulse", ""); code != 404 {
		t.Errorf("privado sin token: %d", code)
	}
	if code, got, _, _ := f.get("/api/v1/projects/acme/abierto/pulse?days=30", ""); code != 200 || got["landed"] != float64(0) {
		t.Errorf("público anónimo: %d %v", code, got)
	}
	if code, _, _, _ := f.get("/api/v1/projects/acme/abierto/pulse?days=900", ""); code != 400 {
		t.Errorf("periodo imposible: %d", code)
	}
}

// A quién preguntar tampoco existe para quien no lee el proyecto.
func TestAQuienPreguntarPrivado(t *testing.T) {
	f := setup(t)
	f.a.SetCommunity(api.CommunityTools{Com: community.New(f.pool, f.q)})
	if code, _, _, _ := f.get("/api/v1/projects/acme/cerrado/maintainers", ""); code != 404 {
		t.Errorf("privado sin token: %d", code)
	}
}
