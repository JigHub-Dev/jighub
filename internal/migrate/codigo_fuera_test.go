package migrate_test

import (
	"testing"

	"jighub/internal/migrate"
	"jighub/internal/store"
)

// La migración dice qué del código no llegó: las ramas que no son la principal y las fusiones.
func TestLaMigracionDiceQueRamasNoLlegaron(t *testing.T) {
	e := newEnv(t)
	e.gh.branches = []map[string]any{{"name": "main"}, {"name": "arreglo/uno"}, {"name": "dos"}}
	e.gh.commits = []map[string]any{{"sha": "a", "parents": []any{map[string]any{"sha": "b"}, map[string]any{"sha": "c"}}}}
	m := e.start(e.existing(migrate.PieceLabels))
	e.run(m.ID)
	notes, err := e.q.ListMigrationNotes(e.ctx, store.ListMigrationNotesParams{MigrationID: m.ID, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, n := range notes {
		if n.Piece == migrate.PieceCode {
			got[n.Ref] = n.Url
		}
	}
	if len(got) != 3 || got["arreglo/uno"] != "https://github.com/acme/app/tree/arreglo/uno" || got["dos"] == "" || got["main"] == "" {
		t.Errorf("notas del código = %v", got)
	}
}
