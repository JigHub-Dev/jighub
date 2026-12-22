package index_test

import (
	"context"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/dbtest"
	"jighub/internal/store"
)

// jig no limita el nombre de agente que trae un commit de Git: uno enorme no puede parar la indexación del tronco.
func TestHugeAgentNameDoesNotStopIndexing(t *testing.T) {
	ctx := context.Background()
	q := store.New(dbtest.Pool(t))
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	long := make([]byte, 20000) // al azar: así tampoco cabe comprimido
	for i := range long {
		long[i] = byte('a' + rand.IntN(26))
	}
	for i, agent := range []string{string(long), "ana/sub"} {
		tx := int64(i + 1)
		if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: tx, Parent: tx - 1, Kind: "land", Agent: agent,
			LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
			t.Fatalf("@%d: %v", tx, err)
		}
	}
	if first, err := q.FirstLaneLand(ctx, store.FirstLaneLandParams{ProjectID: p.ID, Name: "ana"}); err != nil || !first.Valid {
		t.Fatalf("primer cambio del carril: %+v %v", first, err)
	}
}
