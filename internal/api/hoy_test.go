package api_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/store"
)

func TestResumenDelDiaPorAPI(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	for _, p := range []store.Project{f.pub, f.priv} {
		if err := f.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: 1, Kind: "land", Agent: "claude-ana", Motive: "m", Folder: "f",
			LandedAt: pgtype.Timestamptz{Time: time.Now().Add(-time.Hour), Valid: true}}); err != nil {
			t.Fatal(err)
		}
		if err := autoria.Registrar(ctx, f.q, p.ID, 1, f.bot.ID, f.ana.ID); err != nil {
			t.Fatal(err)
		}
	}
	const path = "/api/v1/user/today"
	if code, _, _, _ := f.get(path, ""); code != 401 {
		t.Errorf("sin token: %d", code)
	}
	code, got, _, _ := f.get(path, f.token(t, f.ana, f.ana, authz.UserRead, authz.ProjectRead))
	if code != 200 || got["changes"] != float64(2) || got["email_enabled"] != false {
		t.Fatalf("ana: %d %v", code, got)
	}
	// beto no lee el privado ni es responsable del agente: no cuenta nada.
	code, got, _, _ = f.get(path, f.token(t, f.beto, f.beto, authz.UserRead, authz.ProjectRead))
	if code != 200 || got["changes"] != float64(0) {
		t.Fatalf("beto: %d %v", code, got)
	}
	// Un agente no tiene resumen.
	if code, _, _, _ := f.get(path, f.token(t, f.bot, f.ana, authz.ProjectRead)); code != 403 {
		t.Errorf("agente: %d", code)
	}
}
