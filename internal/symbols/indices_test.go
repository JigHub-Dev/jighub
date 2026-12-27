package symbols_test

import (
	"context"
	"slices"
	"testing"

	"jighub/internal/dbtest"
)

// Cada índice de estas tablas se escribe en cada alta: uno nuevo tiene que entrar en esta lista a sabiendas.
func TestIndicesQueSeEscriben(t *testing.T) {
	pool := dbtest.Pool(t)
	for table, want := range map[string][]string{
		"symbol_def":  {"symbol_def_by_name", "symbol_def_pkey"},
		"symbol_file": {"symbol_file_pkey"}, // con RLS el de palabras no sirve (20261251000100)
		"code_file":   {"code_file_pkey"},   // ni el de trigramas (20261251000008)
	} {
		var got []string
		if err := pool.QueryRow(context.Background(),
			`SELECT array_agg(indexname::text ORDER BY indexname) FROM pg_indexes WHERE schemaname = current_schema() AND tablename = $1`,
			table).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, want) {
			t.Errorf("índices de %s = %v, se esperaban %v", table, got, want)
		}
	}
}
