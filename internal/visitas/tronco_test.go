package visitas

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
)

func TestNovedadesDelTronco(t *testing.T) {
	seen := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	row := func(tx int64, kind, agent string, after time.Duration) store.TrunkIndex {
		return store.TrunkIndex{Tx: tx, Kind: kind, Agent: agent, LandedAt: pgtype.Timestamptz{Time: seen.Add(after), Valid: true}}
	}
	got, more := newSince([]store.TrunkIndex{
		row(9, "land", "bot", time.Hour),
		row(8, "land", "Ana", time.Hour),   // lo entró quien mira
		row(7, "import", "bot", time.Hour), // historia traída
		row(6, "revert", "jigd", time.Minute),
		row(5, "land", "bot", -time.Hour), // ya lo vio
	}, seen, "ana")
	if more || len(got) != 2 || got[0].Tx != 9 || got[1].Tx != 6 {
		t.Fatalf("salió %v (más: %v)", got, more)
	}
	full := make([]store.TrunkIndex, TrunkScan+1)
	for i := range full {
		full[i] = row(int64(len(full)-i), "land", "bot", time.Hour)
	}
	if got, more := newSince(full, seen, ""); !more || len(got) != TrunkScan {
		t.Errorf("con más de %d: %d, más: %v", TrunkScan, len(got), more)
	}
}
