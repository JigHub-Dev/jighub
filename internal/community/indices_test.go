package community_test

import "testing"

// Las listas de comunidad por fecha tienen su índice, y quedó entero (un CONCURRENTLY cortado lo deja inválido).
func TestIndicesDeComunidad(t *testing.T) {
	e := newEnv(t)
	for _, name := range []string{"wiki_revisions_recent_idx", "discussions_new_idx", "discussions_author_idx"} {
		var valid bool
		if err := e.pool.QueryRow(e.ctx, `SELECT i.indisvalid FROM pg_index i WHERE i.indexrelid = to_regclass($1)`, name).Scan(&valid); err != nil || !valid {
			t.Errorf("%s: válido=%v %v", name, valid, err)
		}
	}
}
