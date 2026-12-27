package db_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"jighub/internal/db"
	"jighub/internal/dbtest"
	"jighub/migrations"
)

// indiceSegunElRol es un índice GIN que la seguridad por filas deja sin uso y la migración que lo quita ahí.
type indiceSegunElRol struct {
	version       int64
	tabla, nombre string
	clase         string // lo que su definición tiene que decir al volver atrás
}

// El índice de trigramas de code_file solo se queda donde se puede usar: con un rol sometido a la seguridad por filas sobra.
func TestTrigramasSegunElRol(t *testing.T) {
	probarSegunElRol(t, indiceSegunElRol{20261251000008, "code_file", "code_file_trgm", "gin_trgm_ops"})
}

// Lo mismo con el índice de palabras de symbol_file.
func TestIndiceDePalabrasSegunElRol(t *testing.T) {
	probarSegunElRol(t, indiceSegunElRol{20261251000100, "symbol_file", "symbol_file_words", "(words)"})
}

func probarSegunElRol(t *testing.T, caso indiceSegunElRol) {
	ctx := context.Background()
	indices := func(t *testing.T, pool *pgxpool.Pool) (def string, sobra bool) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT coalesce(max(indexdef) FILTER (WHERE indexname = $2), ''),
			coalesce(bool_or(indexname = $2 || '_sobra'), false)
			FROM pg_indexes WHERE schemaname = current_schema() AND tablename = $1`, caso.tabla, caso.nombre).Scan(&def, &sobra); err != nil {
			t.Fatal(err)
		}
		return def, sobra
	}
	paso := func(t *testing.T, pool *pgxpool.Pool, up bool) {
		t.Helper()
		sqlDB := stdlib.OpenDBFromPool(pool)
		defer sqlDB.Close()
		p, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS, goose.WithAllowOutofOrder(true))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.ApplyVersion(ctx, caso.version, up); err != nil {
			t.Fatal(err)
		}
	}
	vuelta := func(t *testing.T, pool *pgxpool.Pool) {
		t.Helper()
		paso(t, pool, false)
		if def, _ := indices(t, pool); !strings.Contains(def, "USING gin") || !strings.Contains(def, caso.clase) {
			t.Fatalf("la vuelta atrás no lo deja como estaba: %q", def)
		}
	}

	t.Run("sin superusuario se quita", func(t *testing.T) {
		pool := dbtest.Pool(t) // instalación nueva, migrada por un rol sin privilegios
		var super bool
		if err := pool.QueryRow(ctx, `SELECT rolsuper OR rolbypassrls FROM pg_roles WHERE rolname = current_user`).Scan(&super); err != nil {
			t.Fatal(err)
		}
		if super {
			t.Skip("la base de pruebas entra con un superusuario")
		}
		if def, sobra := indices(t, pool); def != "" || sobra {
			t.Fatalf("instalación nueva: %q, sobra %v", def, sobra)
		}
		vuelta(t, pool) // como estaba una instalación antes de actualizar
		paso(t, pool, true)
		if def, sobra := indices(t, pool); def != "" || sobra {
			t.Fatalf("actualizada: %q, sobra %v", def, sobra)
		}
		// Cortada entre el cambio de nombre y el borrado: repetirla termina el trabajo.
		vuelta(t, pool)
		if _, err := pool.Exec(ctx, "ALTER INDEX "+caso.nombre+" RENAME TO "+caso.nombre+"_sobra"); err != nil {
			t.Fatal(err)
		}
		paso(t, pool, true)
		if def, sobra := indices(t, pool); def != "" || sobra {
			t.Fatalf("repetida: %q, sobra %v", def, sobra)
		}
	})

	t.Run("con superusuario se queda", func(t *testing.T) {
		base := dbtest.Pool(t)
		user := os.Getenv("JIGHUB_TEST_SUPERUSUARIO")
		if user == "" {
			user = "postgres"
		}
		cfg := base.Config()
		cfg.ConnConfig.User, cfg.ConnConfig.Password = user, ""
		root, err := pgxpool.NewWithConfig(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(root.Close) // el último en correr: antes hay que borrar la base con él
		name := "jighub_indice_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
		if _, err := root.Exec(ctx, "CREATE DATABASE "+name); err != nil {
			t.Skipf("sin un superusuario con el que probar (JIGHUB_TEST_SUPERUSUARIO): %v", err)
		}
		t.Cleanup(func() {
			if _, err := root.Exec(context.Background(), "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
				t.Error(err)
			}
		})
		cfg = root.Config()
		cfg.ConnConfig.Database = name
		pool, err := pgxpool.NewWithConfig(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pool.Close)
		if _, err := pool.Exec(ctx, "CREATE SCHEMA "+cfg.ConnConfig.RuntimeParams["search_path"]); err != nil {
			t.Fatal(err)
		}
		if err := db.Migrate(ctx, pool); err != nil {
			t.Fatal(err)
		}
		for range 2 { // nueva, y después de volver atrás y actualizar
			if def, sobra := indices(t, pool); def == "" || sobra {
				t.Fatalf("con superusuario tiene que quedarse: %q, sobra %v", def, sobra)
			}
			vuelta(t, pool)
			paso(t, pool, true)
		}
	})
}
