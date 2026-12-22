package db_test

// Una instalación nueva aplica las migraciones por número; una que se actualiza aplica primero las publicadas y después el
// resto, aunque alguna tenga un número menor. Los dos esquemas tienen que salir iguales. testdata/publicada dice cuál es la
// última versión publicada (scripts/jig/publicada.sh la renueva al publicar) y lleva unos datos de muestra sobre su esquema.

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"

	"jighub/internal/db"
	"jighub/migrations"
)

func TestEsquemaAlActualizar(t *testing.T) {
	url := os.Getenv("JIGHUB_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("sin JIGHUB_TEST_DATABASE_URL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute) // sola tarda segundos; en la batería, con carga
	defer cancel()
	version, publicadas := publicada(t)
	muestra, err := os.ReadFile("testdata/publicada/muestra.sql")
	if err != nil {
		t.Fatal(err)
	}

	nueva := baseVacia(ctx, t, url, "nueva")
	if err := db.Migrate(ctx, nueva); err != nil {
		t.Fatalf("instalación nueva: %v", err)
	}

	subida := baseVacia(ctx, t, url, "subida")
	migrarPublicadas(ctx, t, subida, publicadas)
	conn, err := subida.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.Conn().PgConn().Exec(ctx, string(muestra)).ReadAll()
	conn.Release()
	if err != nil {
		t.Fatalf("la muestra no entra en el esquema de %s: %v", version, err)
	}
	if err := db.Migrate(ctx, subida); err != nil {
		t.Fatalf("al actualizar desde %s con datos: %v", version, err)
	}

	a, b := esquema(ctx, t, nueva), esquema(ctx, t, subida)
	nombres := maps.Clone(a)
	maps.Copy(nombres, b)
	for _, objeto := range slices.Sorted(maps.Keys(nombres)) {
		na, sa := a[objeto], b[objeto]
		switch {
		case na == sa:
		case ordenadas(na) == ordenadas(sa) && strings.Contains(objeto, "Type: TABLE;"):
			// Aviso, no fallo: el orden de las columnas solo se nota en un «SELECT *» o un INSERT sin lista.
			fmt.Printf("aviso: el orden de las columnas cambia según se instale o se actualice desde %s: %s\n", version, objeto)
		default:
			t.Errorf("%s\n--- instalación nueva:\n%s\n--- actualizada desde %s:\n%s\nmigraciones posteriores que lo nombran: %s",
				objeto, o(na), version, o(sa), quienes(objeto, publicadas))
		}
	}
}

func o(s string) string {
	if s == "" {
		return "(no está)"
	}
	return s
}

// publicada lee la versión publicada y sus migraciones, y falla si alguna falta o cambió: una publicada no se edita.
func publicada(t *testing.T) (string, fstest.MapFS) {
	t.Helper()
	version, err := os.ReadFile("testdata/publicada/version")
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open("testdata/publicada/migraciones.sha256")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := fstest.MapFS{}
	for s := bufio.NewScanner(f); s.Scan(); {
		suma, nombre, ok := strings.Cut(s.Text(), "  ")
		if !ok {
			t.Fatalf("línea sin suma: %q", s.Text())
		}
		b, err := fs.ReadFile(migrations.FS, nombre)
		if err != nil {
			t.Fatalf("falta la migración publicada %s", nombre)
		}
		if h := sha256.Sum256(b); hex.EncodeToString(h[:]) != suma {
			t.Errorf("la migración publicada %s cambió: no se edita, se corrige con otra nueva", nombre)
		}
		out[nombre] = &fstest.MapFile{Data: b}
	}
	if len(out) == 0 {
		t.Fatal("testdata/publicada/migraciones.sha256 está vacío")
	}
	return strings.TrimSpace(string(version)), out
}

// migrarPublicadas deja la base como la dejó la versión publicada.
func migrarPublicadas(ctx context.Context, t *testing.T, pool *pgxpool.Pool, fsys fstest.MapFS) {
	t.Helper()
	sqlDB := stdlib.OpenDBFromPool(pool)
	defer sqlDB.Close()
	p, err := goose.NewProvider(goose.DialectPostgres, sqlDB, fsys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Up(ctx); err != nil {
		t.Fatalf("migraciones publicadas: %v", err)
	}
	m, err := rivermigrate.New(riverpgxv5.New(pool), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
		t.Fatal(err)
	}
}

func baseVacia(ctx context.Context, t *testing.T, url, sufijo string) *pgxpool.Pool {
	t.Helper()
	admin, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	nombre := admin.Config().Database + "_esquema_" + sufijo + "_" + uuid.NewString()[:8]
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+nombre); err != nil {
		t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Database = nombre
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		c := context.Background()
		if admin, err := pgx.Connect(c, url); err == nil {
			defer admin.Close(c)
			_, _ = admin.Exec(c, "DROP DATABASE IF EXISTS "+nombre+" WITH (FORCE)")
		}
	})
	return pool
}

// esquema devuelve «pg_dump --schema-only» troceado por objeto, sin comentarios ni ajustes de la sesión.
func esquema(ctx context.Context, t *testing.T, pool *pgxpool.Pool) map[string]string {
	t.Helper()
	c := pool.Config().ConnConfig
	cmd := exec.CommandContext(ctx, "pg_dump", "--schema-only", "--no-owner",
		"-h", c.Host, "-p", strconv.Itoa(int(c.Port)), "-U", c.User, "-d", c.Database)
	cmd.Env = append(os.Environ(), "PGPASSWORD="+c.Password)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("pg_dump: %v", err)
	}
	objetos := map[string]string{}
	actual := ""
	for linea := range strings.SplitSeq(string(out), "\n") {
		if cabecera, ok := strings.CutPrefix(linea, "-- Name: "); ok {
			actual, _, _ = strings.Cut(cabecera, "; Owner:")
			actual += ";"
			continue
		}
		// «\restrict» lleva una clave al azar en cada volcado.
		if actual == "" || linea == "" || strings.HasPrefix(linea, "--") || strings.HasPrefix(linea, `\`) ||
			strings.HasPrefix(linea, "SET default_") {
			continue
		}
		objetos[actual] += linea + "\n"
	}
	if len(objetos) < 50 {
		t.Fatalf("el volcado de %s solo trae %d objetos", c.Database, len(objetos))
	}
	return objetos
}

func ordenadas(cuerpo string) string {
	lineas := strings.Split(cuerpo, "\n")
	for i, l := range lineas {
		lineas[i] = strings.TrimSuffix(l, ",")
	}
	slices.Sort(lineas)
	return strings.Join(lineas, "\n")
}

// quienes nombra las migraciones posteriores a la publicada que mencionan el objeto, para saber a quién le toca.
func quienes(objeto string, publicadas fstest.MapFS) string {
	nombre, _, _ := strings.Cut(objeto, ";")
	campos := strings.Fields(nombre)
	if len(campos) == 0 {
		return "?"
	}
	nombre, _, _ = strings.Cut(campos[len(campos)-1], "(")
	var out []string
	todas, _ := fs.Glob(migrations.FS, "*.sql")
	for _, m := range todas {
		if _, ok := publicadas[m]; ok {
			continue
		}
		if b, err := fs.ReadFile(migrations.FS, m); err == nil && strings.Contains(string(b), nombre) {
			out = append(out, m)
		}
	}
	if len(out) == 0 {
		return "ninguna"
	}
	return strings.Join(out, ", ")
}
