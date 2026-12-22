package deployments_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/deployments"
	"jighub/internal/store"
)

// Un entorno que solo admite verificados rechaza lo posterior al verde y los @N que aún llevan un cambio que el verificador
// revirtió después; una reversión hecha por una persona no cuenta, y volver atrás no lo exige.
func TestSoloVerificados(t *testing.T) {
	e := setup(t)
	of := int64(4)
	if err := e.q.UpsertTrunkRecord(e.ctx, store.UpsertTrunkRecordParams{ProjectID: e.p.ID, Tx: 6, Parent: 5, Kind: "revert", OfTx: &of, Agent: "jigd", Motive: "Revierte @4", Files: 1,
		LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	e.environment(t, deployments.EnvironmentInput{Name: "produccion", VerifiedOnly: true})
	try := func(tx uint64) error {
		_, err := e.svc.Request(e.ctx, e.p, who(e.owner), deployments.Request{Environment: "produccion", Tx: tx})
		return err
	}
	wantKind(t, "sin saber qué está verificado", try(3), deployments.KindInvalid, "")

	e.svc.Verified = func(context.Context, store.Project) (uint64, error) { return 5, nil }
	e.svc.ByVerifier = func(_ context.Context, _ store.Project, tx uint64) bool { return tx == 6 }
	wantKind(t, "posterior al verde", try(6), deployments.KindInvalid, "")
	wantKind(t, "lleva el cambio revertido", try(5), deployments.KindInvalid, "")
	if err := try(3); err != nil {
		t.Fatalf("anterior al cambio roto: %v", err)
	}
	e.svc.ByVerifier = func(context.Context, store.Project, uint64) bool { return false }
	if err := try(5); err != nil {
		t.Fatalf("lo que revirtió una persona no bloquea: %v", err)
	}
}
