package dbtest

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func copiaNacida(base string, t time.Time) string {
	return base + "_t_" + strconv.FormatInt(t.Unix(), 36) + "_" + uuid.NewString()[:8]
}

func TestSobrantesSoloNombresPropiosYViejos(t *testing.T) {
	ahora := time.Now()
	vieja, nueva := ahora.Add(-31*time.Minute), ahora.Add(-29*time.Minute)
	sobran := []string{copiaNacida("jighub_agentes", vieja), copiaNacida("bat_3", vieja), copiaNacida("jighub_test", ahora.Add(-48*time.Hour))}
	stamp := strconv.FormatInt(vieja.Unix(), 36)
	quedan := []string{
		"postgres", "template0", "template1", "jighub", "jighub_dev", "jighub_test", "jighub_agentes",
		"jighub_arranque_0a1b2c3d4e5f", "jighub_esquema_nueva_0a1b2c3d", "jighub_plantilla_0123456789abcdef_0a1b2c3d",
		copiaNacida("jighub_agentes", nueva), copiaNacida("jighub_agentes", ahora.Add(time.Hour)), copiaNacida("Ajena", vieja), copiaNacida("con-guion", vieja),
		"x_t_" + stamp + "_0a1b2c3",    // hex corto
		"x_t_" + stamp + "_0a1b2c3d9",  // hex largo
		"x_t_" + stamp + "_0a1b2c3g",   // no es hex
		"x_t_" + stamp + "_0a1b2c3d_x", // algo detrás
		"xat_" + stamp + "_0a1b2c3d",   // sin el guion bajo de «_t_»
		"x_t_backup_deadbeef",          // forma parecida, fecha imposible
		"x_t_000000_deadbeef",
		"prod_t_data",
	}
	var bases []baseHallada
	for _, n := range append(slices.Clone(sobran), quedan...) {
		bases = append(bases, baseHallada{Nombre: n})
	}
	bases = append(bases, baseHallada{Nombre: copiaNacida("jighub_agentes", vieja), EnUso: true})
	quitar, porSellar := sobrantes(bases, ahora, "")
	if !slices.Equal(quitar, sobran) || len(porSellar) != 0 {
		t.Fatalf("quitar = %q, porSellar = %q; quería quitar %q", quitar, porSellar, sobran)
	}
}

func TestSobrantesPlantillas(t *testing.T) {
	ahora := time.Now()
	stale, fresh := sello(ahora.Add(-time.Hour)), sello(ahora.Add(-time.Minute))
	p := func(oid uint32, nota string) baseHallada {
		return baseHallada{Nombre: fmt.Sprintf("jighub_plantilla_%016x", oid), OID: oid, Nota: nota}
	}
	enUso := p(3, stale)
	enUso.EnUso = true
	bases := []baseHallada{p(1, stale), p(10, stale), p(9, stale), p(8, ""), p(7, stale), p(6, stale),
		p(5, fresh), p(4, ""), enUso, p(2, stale), p(11, "")}
	// Con la 11, las cinco más nuevas son 11, 10, 9, 8 y 7; la 2 es la de este proceso.
	quitar, porSellar := sobrantes(bases, ahora, p(2, "").Nombre)
	if want := []string{p(6, "").Nombre, p(1, "").Nombre}; !slices.Equal(quitar, want) {
		t.Fatalf("quitar = %q, quería %q", quitar, want)
	}
	if want := []string{p(4, "").Nombre}; !slices.Equal(porSellar, want) {
		t.Fatalf("porSellar = %q, quería %q", porSellar, want)
	}
}

// Las copias libres se quitan cuando llevan rato sin usarse, sean de las migraciones que sean.
func TestSobrantesCopiasLibres(t *testing.T) {
	ahora := time.Now()
	libre := func(n int, usada time.Time, enUso bool) baseHallada {
		return baseHallada{Nombre: fmt.Sprintf("jighub_libre_0123456789abcdef_%08x", n),
			Nota: fmt.Sprintf(`{"usada":%d}`, usada.Unix()), EnUso: enUso}
	}
	vieja, sinNota := libre(1, ahora.Add(-31*time.Minute), false), libre(2, ahora, false)
	sinNota.Nota = ""
	bases := []baseHallada{vieja, sinNota, libre(3, ahora.Add(-29*time.Minute), false), libre(4, ahora.Add(-time.Hour), true),
		{Nombre: "jighub_libre_de_otra_cosa"}}
	quitar, _ := sobrantes(bases, ahora, "")
	if want := []string{vieja.Nombre, sinNota.Nombre}; !slices.Equal(quitar, want) {
		t.Fatalf("quitar = %q, quería %q", quitar, want)
	}
}

// Contra el servidor: solo actúa en uno desechable.
func TestLimpiarEnElServidor(t *testing.T) {
	url := os.Getenv("JIGHUB_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("sin JIGHUB_TEST_DATABASE_URL")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	if !desechable(ctx, admin) {
		t.Skip("este PostgreSQL tiene fsync encendido: la limpieza no actúa en él")
	}
	crear := func(born time.Time) string {
		t.Helper()
		name := copiaNacida(admin.Config().Database, born)
		if _, err := admin.Exec(ctx, "CREATE DATABASE "+name+" STRATEGY FILE_COPY"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { drop(ctx, url, name) })
		return name
	}
	conConexion := crear(time.Now().Add(-time.Hour))
	pool, err := open(ctx, url, conConexion)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close) // se cierra antes del drop: las limpiezas van al revés
	if err := pool.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	reciente, abandonada := crear(time.Now()), crear(time.Now().Add(-time.Hour))

	limpiar(ctx, admin, "")

	for name, want := range map[string]bool{abandonada: false, conConexion: true, reciente: true} {
		var hay bool
		if err := admin.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_database WHERE datname = $1)", name).Scan(&hay); err != nil {
			t.Fatal(err)
		}
		if hay != want {
			t.Errorf("%s: existe = %v, quería %v", name, hay, want)
		}
	}
}
