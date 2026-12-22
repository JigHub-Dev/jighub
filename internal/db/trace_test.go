package db_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"jighub/internal/db"
	"jighub/internal/obs"
)

func TestPoolTracesQueries(t *testing.T) {
	url := os.Getenv("JIGHUB_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("sin JIGHUB_TEST_DATABASE_URL")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, "-- name: Prueba :exec\nSELECT pg_sleep(1.1)"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "SELECT * FROM tabla_que_no_existe"); err == nil {
		t.Fatal("debía fallar")
	}
	var b strings.Builder
	obs.Default.Write(&b, "t", nil)
	out := b.String()
	for _, want := range []string{
		`jighub_db_query_duration_seconds_bucket{le="+Inf"}`,
		`jighub_db_slow_queries_total{kind="select"} 1`,
		`jighub_db_query_errors_total{kind="select"} 1`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
}
