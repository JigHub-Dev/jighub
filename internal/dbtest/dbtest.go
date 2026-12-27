// Package dbtest da a cada prueba una base aislada: copia de una plantilla ya migrada.
package dbtest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/db"
	"jighub/internal/rls"
	"jighub/migrations"
)

// schema es el esquema de cada copia. No es public para que nada dependa de él sin querer.
const schema = "prueba"

// Pool devuelve un pool sobre una base propia de la prueba, ya migrada. Migrar lleva segundos y copiar, décimas: la primera
// prueba deja una plantilla migrada y las demás la copian, o toman una copia ya usada y vaciada (reuso.go). Sin
// JIGHUB_TEST_DATABASE_URL la prueba se salta.
func Pool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("JIGHUB_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("sin JIGHUB_TEST_DATABASE_URL")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatalf("conectando a la base de pruebas: %v", err)
	}
	defer admin.Close(ctx)
	actual, err := plantillaActual()
	if err != nil {
		t.Fatalf("plantilla de la base de pruebas: %v", err)
	}
	cleaning.Do(func() { go limpiarServidor(context.WithoutCancel(ctx), admin.Config(), actual) })
	// Lleva el nombre de la base que se dio: bateria.sh borra al empezar las copias de la suya.
	base := admin.Config().Database
	reusar := reusable(ctx, url)
	// El nombre de una copia prestada lleva cuándo se tomó: si el proceso muere, la limpieza la quita.
	sufijo := func() string { return strconv.FormatInt(time.Now().Unix(), 36) + "_" + uuid.NewString()[:8] }
	name, prefijo := base+"_t_"+sufijo(), prefijoLibre(actual)
	for intento := 1; !reusar || !tomar(ctx, admin, prefijo, name); intento++ {
		template, err := migrated(ctx, admin, url)
		if err != nil {
			t.Fatalf("plantilla de la base de pruebas: %v", err)
		}
		sellar(ctx, admin, template)
		// FILE_COPY (PostgreSQL 15 o posterior, como piden las migraciones): copiar los archivos de una plantilla ya migrada cuesta
		// menos que pasarla entera por el WAL, que es lo que se hace por omisión.
		_, err = admin.Exec(ctx, "CREATE DATABASE "+name+" TEMPLATE "+template+" STRATEGY FILE_COPY")
		if err == nil {
			break
		}
		// La limpieza de otro proceso pudo quitar la plantilla entre medias (3D000: no existe): se vuelve a migrar.
		var pg *pgconn.PgError
		if intento < 3 && errors.As(err, &pg) && pg.Code == "3D000" {
			continue
		}
		t.Fatalf("copiando la plantilla (¿el rol de pruebas tiene CREATEDB?): %v", err)
	}
	var antes *estado
	if reusar {
		if antes, err = preparar(ctx, url, name); err != nil {
			t.Fatalf("mirando la copia de la base de pruebas: %v", err)
		}
	}
	pool, err := open(ctx, url, name)
	if err != nil {
		t.Fatal(err)
	}
	// Las pruebas parten con «clonar sin cuenta» encendido, para que un proyecto público lo sea también en jig; de fábrica está
	// apagado, y lo prueba quien borra la fila (web/clonar_test.go).
	if _, err := pool.Exec(ctx, "INSERT INTO instance_settings (key, value) VALUES ('lecturas_publicas', 'true')"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		ctx := context.WithoutCancel(ctx)
		if antes != nil && !t.Failed() {
			devolver(ctx, url, base, name, prefijo, sufijo(), antes)
			return
		}
		drop(ctx, url, name)
	})
	return pool
}

var cleaning sync.Once

// drop borra con el superusuario si lo hay: el rol de pruebas no puede cortar una conexión suya, ni la que aún se está cerrando.
func drop(ctx context.Context, url, name string) {
	admin, err := superusuario(ctx, url, "postgres")
	if err != nil {
		admin, err = pgx.Connect(ctx, url)
	}
	if err != nil {
		return
	}
	defer admin.Close(ctx)
	_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)") // FORCE: la prueba pudo dejar otra conexión
}

func open(ctx context.Context, url, database string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	cfg.ConnConfig.Database = database
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	cfg.ConnConfig.RuntimeParams["jit"] = "off" // como db.Connect: compilar una consulta de milisegundos le añade 100-200 ms
	cfg.ConnConfig.Tracer = db.Tracer()         // como en producción: la web distingue un fallo de la base de un «no existe»
	db.UUIDDirecto(cfg)
	return pgxpool.NewWithConfig(ctx, cfg)
}

// plantillaActual es el nombre de la plantilla de estas migraciones.
func plantillaActual() (string, error) {
	h := sha256.New()
	files, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		return "", err
	}
	for _, f := range files {
		b, err := fs.ReadFile(migrations.FS, f)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s %d\n%s", f, len(b), b)
	}
	return "jighub_plantilla_" + hex.EncodeToString(h.Sum(nil))[:16], nil
}

// migrated devuelve el nombre de la plantilla de estas migraciones, y la crea si falta. Se migra con otro nombre y se
// renombra al terminar: una plantilla a medias, de una corrida cortada, nunca se copia.
func migrated(ctx context.Context, admin *pgx.Conn, url string) (string, error) {
	name, err := plantillaActual()
	if err != nil {
		return "", err
	}
	exists := func() (ok bool, err error) {
		err = admin.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_database WHERE datname = $1)", name).Scan(&ok)
		return ok, err
	}
	if ok, err := exists(); ok || err != nil {
		return name, err
	}
	// Una sola prueba la crea; las demás de la misma base esperan aquí. Desde otra base (el candado es de cada una) pueden
	// crearla a la vez: cada una con su borrador, y vale la primera que lo renombre.
	if _, err := admin.Exec(ctx, "SELECT pg_advisory_lock(hashtext($1))", name); err != nil {
		return "", err
	}
	defer admin.Exec(ctx, "SELECT pg_advisory_unlock(hashtext($1))", name) //nolint:errcheck // la conexión se cierra enseguida
	if ok, err := exists(); ok || err != nil {
		return name, err
	}
	draft := name + "_" + uuid.NewString()[:8]
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+draft); err != nil {
		return "", err
	}
	defer drop(ctx, url, draft) // ya no existe si se renombró
	pool, err := open(ctx, url, draft)
	if err != nil {
		return "", err
	}
	_, err = pool.Exec(ctx, "CREATE SCHEMA "+schema)
	if err == nil {
		err = db.Migrate(ctx, pool)
	}
	pool.Close()
	if err != nil {
		return "", fmt.Errorf("migrando: %w", err)
	}
	if _, err = admin.Exec(ctx, "ALTER DATABASE "+draft+" RENAME TO "+name); err != nil {
		if ok, _ := exists(); ok {
			return name, nil
		}
	}
	return name, err
}

// AppRole es el rol sin privilegios con el que prueba la RLS: el usuario de las pruebas es superusuario, y un superusuario se
// salta toda política. Se crea (una vez por servidor, nunca borrado) y recibe permiso sobre las tablas del esquema de la
// prueba; con `SET ROLE` + este nombre las consultas obedecen la RLS como lo hará la aplicación en producción.
func AppRole(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	const role = "jighub_test_app"
	ctx := context.Background()
	// Dos paquetes de prueba a la vez pueden crearlo: pierde uno con duplicate_object o unique_violation y no pasa nada.
	_, err := pool.Exec(ctx, `DO $$ BEGIN
		IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = '`+role+`') THEN
			CREATE ROLE `+role+` NOLOGIN NOSUPERUSER NOBYPASSRLS;
		END IF;
	EXCEPTION WHEN duplicate_object OR unique_violation THEN NULL; END $$`)
	if err != nil {
		// Falla y no se salta: sin este rol, el aislamiento entre organizaciones se quedaría sin probar sin que nadie lo note.
		t.Fatalf("falta el rol %s. Créalo una vez como superusuario:\n  CREATE ROLE %s NOLOGIN; GRANT %s TO <usuario de pruebas>;\n%v", role, role, role, err)
	}
	var schema string
	if err := pool.QueryRow(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		fmt.Sprintf("GRANT USAGE ON SCHEMA %s TO %s", schema, role),
		fmt.Sprintf("GRANT ALL ON ALL TABLES IN SCHEMA %s TO %s", schema, role),
		fmt.Sprintf("GRANT ALL ON ALL SEQUENCES IN SCHEMA %s TO %s", schema, role),
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return role
}

// CloudPool es un pool como el del modo cloud sobre el mismo esquema de prueba que `admin` (el de Pool): con el gancho de
// organización de package rls y cada conexión con el rol de AppRole, o sea, sometida a la RLS. Se cierra sola al terminar.
func CloudPool(t *testing.T, admin *pgxpool.Pool) *pgxpool.Pool {
	t.Helper()
	return CloudPoolSize(t, admin, 0)
}

// CloudPoolSize es CloudPool con como mucho max conexiones (0: las de siempre).
func CloudPoolSize(t *testing.T, admin *pgxpool.Pool, max int32) *pgxpool.Pool {
	t.Helper()
	role := AppRole(t, admin)
	cfg := admin.Config()
	if max > 0 {
		cfg.MaxConns, cfg.MinConns = max, 0
	}
	rls.Install(cfg)
	antes := cfg.AfterConnect // el de open (db.UUIDDirecto)
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		if antes != nil {
			if err := antes(ctx, c); err != nil {
				return err
			}
		}
		_, err := c.Exec(ctx, "SET ROLE "+role)
		return err
	}
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}
