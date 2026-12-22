package api_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestNombresSinVincular(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	for i, a := range []string{"zeta", "alfa", "git"} {
		if err := f.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: f.priv.ID, Tx: int64(i + 1), Parent: int64(i), Kind: "land", Agent: a, Motive: "m",
			LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
	const path = "/api/v1/orgs/acme/unlinked-names"
	maint := f.token(t, f.ana, f.ana, authz.OrgRead)
	if code, _, _, _ := f.get(path, maint); code != 403 {
		t.Fatalf("quien no administra: %d", code)
	}
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	code, _, arr, _ := f.get(path, maint)
	if code != 200 || !slices.Equal(slugs(arr, "name"), []string{"alfa", "zeta"}) {
		t.Fatalf("dueña: %d %v", code, arr)
	}
	if code, _, _, _ := f.get(path, f.token(t, f.bot, f.ana, authz.OrgRead)); code == 200 {
		t.Fatal("un agente no lee los nombres sin vincular")
	}
	if code, _, _, _ := f.get(path, ""); code != 401 {
		t.Fatalf("anónimo: %d", code)
	}
}
