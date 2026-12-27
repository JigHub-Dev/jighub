package dbtest

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// copia es una base recién hecha de la plantilla, con un prefijo libre que solo conoce esta prueba: así nadie más la toma.
type copia struct {
	url, base, name, prefijo string
	admin                    *pgx.Conn
	e                        *estado
}

func nuevaCopia(t *testing.T) *copia {
	t.Helper()
	url := os.Getenv("JIGHUB_TEST_DATABASE_URL")
	ctx := context.Background()
	if url == "" || !reusable(ctx, url) {
		t.Skip("sin un PostgreSQL desechable de pruebas")
	}
	admin, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close(ctx) })
	template, err := migrated(ctx, admin, url)
	if err != nil {
		t.Fatal(err)
	}
	c := &copia{url: url, base: admin.Config().Database, admin: admin,
		prefijo: "jighub_libre_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16] + "_"}
	c.name = c.base + "_t_zzzzzz_" + uuid.NewString()[:8]
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+c.name+" TEMPLATE "+template+" STRATEGY FILE_COPY"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		rows, _ := admin.Query(ctx, "SELECT datname FROM pg_database WHERE starts_with(datname, $1) OR datname = $2", c.prefijo, c.name)
		names, _ := pgx.CollectRows(rows, pgx.RowTo[string])
		for _, n := range names {
			drop(ctx, url, n)
		}
	})
	if c.e, err = preparar(ctx, url, c.name); err != nil {
		t.Fatal(err)
	}
	return c
}

func (c *copia) exec(t *testing.T, sql ...string) {
	t.Helper()
	conn, err := superusuario(context.Background(), c.url, c.name)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	for _, q := range append([]string{"SET search_path = " + schema}, sql...) {
		if _, err := conn.Exec(context.Background(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

// vuelta devuelve la copia y la vuelve a tomar; false si no quedó libre.
func (c *copia) vuelta(t *testing.T) bool {
	t.Helper()
	ctx := context.Background()
	devolver(ctx, c.url, c.base, c.name, c.prefijo, "zzzzzz_"+uuid.NewString()[:8], c.e)
	next := c.base + "_t_zzzzzz_" + uuid.NewString()[:8]
	if !tomar(ctx, c.admin, c.prefijo, next) {
		return false
	}
	c.name = next
	var err error
	if c.e, err = preparar(ctx, c.url, c.name); err != nil {
		t.Fatal(err)
	}
	return true
}

// foto es todo lo que una prueba puede ver de su base: filas de cada tabla, secuencias y lo que cree el planificador.
func (c *copia) foto(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	conn, err := superusuario(ctx, c.url, c.name)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	rows, err := conn.Query(ctx, "SELECT oid::regclass::text FROM pg_class WHERE relkind IN ('r', 'm') AND relnamespace = 'prueba'::regnamespace ORDER BY 1")
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	for _, table := range tables {
		sum, err := filas(ctx, conn, table)
		if err != nil {
			t.Fatal(err)
		}
		out.WriteString(table + " " + sum + "\n")
	}
	seqs, err := secuencias(ctx, conn)
	if err != nil {
		t.Fatal(err)
	}
	var resto string
	if err := conn.QueryRow(ctx, `SELECT concat((SELECT count(*) FROM pg_stats WHERE schemaname = 'prueba'),
		' ', (SELECT sum(reltuples) FROM pg_class WHERE relnamespace = 'prueba'::regnamespace AND relkind = 'r'))`).Scan(&resto); err != nil {
		t.Fatal(err)
	}
	return out.String() + fmt.Sprint(seqs) + " " + resto
}

// Una copia usada vuelve como recién hecha: sin las filas (tampoco las de solo alta), secuencias ni estadísticas de la prueba
// anterior, y lo que aquella dejara conectado no llega a ella.
func TestCopiaDevueltaQuedaComoNueva(t *testing.T) {
	c := nuevaCopia(t)
	ctx := context.Background()
	nueva := c.foto(t)
	vieja := c.name
	suelta, err := superusuario(ctx, c.url, vieja)
	if err != nil {
		t.Fatal(err)
	}
	defer suelta.Close(ctx)
	c.exec(t,
		"INSERT INTO prueba.users (handle, display_name) VALUES ('ana', 'Ana')",
		"INSERT INTO prueba.instance_settings (key, value) VALUES ('lecturas_publicas', 'true')",
		"INSERT INTO prueba.audit_events (action) VALUES ('x')",
		"DELETE FROM prueba.plans", // también las filas de fábrica vuelven
		"SELECT setval((SELECT format('%I.%I', schemaname, sequencename) FROM pg_sequences WHERE last_value IS NULL ORDER BY 1 LIMIT 1), 900, false)",
		"VACUUM ANALYZE prueba.issues",
		"ANALYZE prueba.users")
	if c.foto(t) == nueva {
		t.Fatal("la prueba no ensució nada")
	}
	if !c.vuelta(t) {
		t.Fatal("una copia con solo datos se reaprovecha")
	}
	if got := c.foto(t); got != nueva {
		t.Fatalf("no quedó como nueva:\n%s", diferencias(nueva, got))
	}
	if err := suelta.Ping(ctx); err == nil {
		t.Fatal("la conexión que dejó la prueba anterior sigue viva")
	}
	if c.e.Usos != 1 {
		t.Fatalf("usos = %d", c.e.Usos)
	}
}

func diferencias(a, b string) string {
	var out []string
	x, y := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := range min(len(x), len(y)) {
		if x[i] != y[i] {
			out = append(out, x[i]+" → "+y[i])
		}
	}
	return strings.Join(out, "\n")
}

// Lo que cambia más que datos no se reaprovecha: se borra.
func TestCopiaCambiadaSeBorra(t *testing.T) {
	for name, sql := range map[string][]string{
		"tabla nueva":                    {"CREATE TABLE prueba.sobra (n int)"},
		"disparador apagado y encendido": {"ALTER TABLE prueba.audit_events DISABLE TRIGGER audit_events_solo_alta", "ALTER TABLE prueba.audit_events ENABLE TRIGGER audit_events_solo_alta"},
		"columna":                        {"ALTER TABLE prueba.users ADD COLUMN sobra int"},
		"disparador apagado":             {"ALTER TABLE prueba.audit_events DISABLE TRIGGER audit_events_solo_alta"},
		"permisos":                       {"GRANT SELECT ON prueba.users TO jighub_test_app"},
		"índice":                         {"CREATE INDEX ON prueba.users (display_name)"},
		"ajuste de la base":              {"DO $$ BEGIN EXECUTE format('ALTER DATABASE %I SET work_mem = ''8MB''', current_database()); END $$"},
	} {
		t.Run(name, func(t *testing.T) {
			c := nuevaCopia(t)
			vieja := c.name
			c.exec(t, sql...)
			if c.vuelta(t) {
				t.Fatal("se reaprovechó")
			}
			var n int
			if err := c.admin.QueryRow(context.Background(), "SELECT count(*) FROM pg_database WHERE datname = $1 OR starts_with(datname, $2)", vieja, c.prefijo).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n != 0 {
				t.Fatalf("quedaron %d bases", n)
			}
		})
	}
}

// Una copia se borra aunque siga conectada a ella una sesión de superusuario, como la que la vacía mientras se cierra.
func TestCopiaConSuperusuarioSeBorra(t *testing.T) {
	c := nuevaCopia(t)
	ctx := context.Background()
	abierta, err := superusuario(ctx, c.url, c.name)
	if err != nil {
		t.Fatal(err)
	}
	defer abierta.Close(ctx)
	drop(ctx, c.url, c.name)
	var hay bool
	if err := c.admin.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_database WHERE datname = $1)", c.name).Scan(&hay); err != nil || hay {
		t.Fatalf("sigue ahí: %v %v", hay, err)
	}
}
