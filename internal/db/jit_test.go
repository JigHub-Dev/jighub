package db

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Todo camino por el que jighub abre una conexión sale con el JIT apagado, salvo que la URL diga otra cosa.
func TestConexionesSinJIT(t *testing.T) {
	url := os.Getenv("JIGHUB_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("sin JIGHUB_TEST_DATABASE_URL")
	}
	ctx := context.Background()
	jit := func(t *testing.T, row pgx.Row) string {
		t.Helper()
		var v string
		if err := row.Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	for name, open := range map[string]func(context.Context, string, ...Option) (*pgxpool.Pool, error){"single": Connect, "cloud": ConnectCloud} {
		t.Run(name, func(t *testing.T) {
			pool, err := open(ctx, url)
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			if v := jit(t, pool.QueryRow(ctx, "SHOW jit")); v != "off" {
				t.Errorf("en el pool, jit=%q", v)
			}
			// Los cerrojos abren su conexión copiando la configuración del pool (candado.propia).
			conn, err := pgx.ConnectConfig(ctx, pool.Config().ConnConfig)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close(ctx)
			if v := jit(t, conn.QueryRow(ctx, "SHOW jit")); v != "off" {
				t.Errorf("fuera del pool, jit=%q", v)
			}
		})
	}
	t.Run("manda la URL", func(t *testing.T) {
		sep := "?"
		if strings.Contains(url, "?") {
			sep = "&"
		}
		if !strings.Contains(url, "://") {
			sep = " "
		}
		pool, err := Connect(ctx, url+sep+"jit=on")
		if err != nil {
			t.Fatal(err)
		}
		defer pool.Close()
		if v := jit(t, pool.QueryRow(ctx, "SHOW jit")); v != "on" {
			t.Errorf("con jit=on en la URL, jit=%q", v)
		}
	})
}
