package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"

	"jighub/internal/candado"
	"jighub/internal/migcheck"
	"jighub/internal/rls"
	"jighub/migrations"
)

// Actualizar sin cortes: la versión nueva migra mientras la anterior sigue atendiendo contra la misma base (docs/ACTUALIZAR.md).

const (
	candadoMigrar   = "jighub:migrar"    // solo migra un proceso a la vez
	candadoEnMarcha = "jighub:en-marcha" // compartido por cada proceso que atiende

	// Cada paso que no pudo con un candado en migcheck.PlazoBloqueo se repite tras una pausa, en la que pasa lo que hacía cola.
	// Se insiste 86 s (35×1,5 + 34×1) antes de rendirse, por cada migración.
	intentos      = 35
	pausaIntentos = time.Second

	// RiverRevisada es la última migración de River que alguien miró: sirve para la versión anterior. Al actualizar River hay que
	// leer las nuevas y subir el número (TestRiverRevisada lo recuerda).
	RiverRevisada = 8
)

// Pendientes es lo que le falta a la base para este binario.
type Pendientes struct {
	BaseVacia bool // instalación nueva: no hay versión anterior que proteger
	Goose     []string
	River     []int
	Hallazgos []migcheck.Hallazgo
	// Desconocidas son versiones aplicadas que este binario no trae: la base es de una versión posterior.
	Desconocidas []int64
}

// RequiereCorte dice si alguna pendiente no sirve para la versión que ahora atiende.
func (p Pendientes) RequiereCorte() bool {
	if p.BaseVacia {
		return false
	}
	return slices.ContainsFunc(p.Hallazgos, migcheck.Hallazgo.Corte) || slices.ContainsFunc(p.River, func(v int) bool { return v > RiverRevisada })
}

// ErrRequiereCorte es el arranque que se niega a migrar porque dejaría rota a la versión que sigue atendiendo.
var ErrRequiereCorte = errors.New("hay migraciones que la versión en marcha no soporta: párala antes de arrancar esta (corte avisado) o " + // idioma: no, para quien opera el servidor
	"publica el cambio en dos versiones; detalle con `jighub admin migraciones-pendientes`") // idioma: no, para quien opera el servidor

// MigracionesPendientes mira, sin escribir nada, qué migraciones le faltan a la base y si alguna obliga a cortar.
func MigracionesPendientes(ctx context.Context, pool *pgxpool.Pool) (Pendientes, error) {
	ctx = rls.Maintenance(ctx, "migraciones")
	var p Pendientes
	nombres, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		return p, err
	}
	aplicadas, err := versiones(ctx, pool, "goose_db_version", "SELECT version_id FROM goose_db_version WHERE is_applied AND version_id > 0")
	if err != nil {
		return p, fmt.Errorf("versiones aplicadas: %w", err)
	}
	p.BaseVacia = len(aplicadas) == 0
	type migracion struct {
		v      int64
		nombre string
	}
	var faltan []migracion
	conocidas := map[int64]bool{}
	for _, n := range nombres {
		pref, _, _ := strings.Cut(n, "_")
		v, err := strconv.ParseInt(pref, 10, 64)
		if err != nil {
			return p, fmt.Errorf("migración %s sin número: %w", n, err) // idioma: no, para quien opera el servidor
		}
		conocidas[v] = true
		if !aplicadas[v] {
			faltan = append(faltan, migracion{v, n})
		}
	}
	for v := range aplicadas {
		if !conocidas[v] {
			p.Desconocidas = append(p.Desconocidas, v)
		}
	}
	slices.Sort(p.Desconocidas)
	slices.SortFunc(faltan, func(a, b migracion) int { return int(a.v - b.v) })

	revisor, err := migcheck.NuevoRevisor(migrations.FS)
	if err != nil {
		return p, err
	}
	for _, m := range faltan {
		p.Goose = append(p.Goose, m.nombre)
		hs, err := revisor.Revisar(m.nombre)
		if err != nil {
			return p, err
		}
		if !p.BaseVacia {
			p.Hallazgos = append(p.Hallazgos, hs...)
		}
	}

	river, err := versiones(ctx, pool, "river_migration", "SELECT version FROM river_migration WHERE line = 'main'")
	if err != nil {
		return p, fmt.Errorf("migraciones de river aplicadas: %w", err) // idioma: no, para quien opera el servidor
	}
	m, err := rivermigrate.New(riverpgxv5.New(pool), nil)
	if err != nil {
		return p, fmt.Errorf("migraciones de river: %w", err) // idioma: no, para quien opera el servidor
	}
	for _, v := range m.AllVersions() {
		if !river[int64(v.Version)] {
			p.River = append(p.River, v.Version)
		}
	}
	return p, nil
}

// versiones lee los números de una tabla de control; si todavía no existe, ninguno.
func versiones(ctx context.Context, pool *pgxpool.Pool, tabla, consulta string) (map[int64]bool, error) {
	var existe bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", tabla).Scan(&existe); err != nil || !existe {
		return nil, err
	}
	rows, err := pool.Query(ctx, consulta)
	if err != nil {
		return nil, err
	}
	vs, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, err
	}
	out := make(map[int64]bool, len(vs))
	for _, v := range vs {
		out[v] = true
	}
	return out, nil
}

// Paso es un cambio de datos que no cabe en una migración SQL porque necesita algo de la aplicación (su clave). Migrate lo corre
// después de las migraciones, con el turno de migrar en la mano y en cada arranque: tiene que poder repetirse, y si falla no
// dejar nada cambiado. Como una migración con corte, no se aplica con otro proceso atendiendo.
type Paso struct {
	Nombre string // qué hace, para el error
	// Falta dice si queda algo; si no, no se toca nada ni se exige el corte.
	Falta   func(context.Context, *pgxpool.Pool) (bool, error)
	Aplicar func(context.Context, *pgxpool.Pool) error
}

// Migrate aplica las migraciones pendientes de jighub (goose), después las de River y después los pasos. Solo un proceso a la vez: los demás
// esperan y encuentran el trabajo hecho. Si alguna pendiente no sirve para la versión anterior y queda otro proceso atendiendo,
// no toca nada y devuelve ErrRequiereCorte.
func Migrate(ctx context.Context, pool *pgxpool.Pool, pasos ...Paso) error {
	ctx = rls.Maintenance(ctx, "migraciones") // rellenan y reescriben datos de todas las organizaciones
	ctx = candado.Fijo(ctx)                   // arranque: una a la vez, y la de «en marcha» se pide con la de migrar en la mano
	return candado.EnTurno(ctx, pool, candadoMigrar, func(ctx context.Context) error {
		p, err := MigracionesPendientes(ctx, pool)
		if err != nil {
			return fmt.Errorf("migraciones: %w", err)
		}
		if p.RequiereCorte() {
			solo, err := candado.Intentar(ctx, pool, candadoEnMarcha)
			if err != nil {
				return err
			}
			if solo == nil {
				return ErrRequiereCorte
			}
			solo.Soltar(ctx)
		}
		if err := aplicar(ctx, pool, p); err != nil {
			return err
		}
		if !p.BaseVacia && slices.ContainsFunc(p.Goose, revisaOrganizacion) {
			avisarDescuadres(ctx, pool)
		}
		for _, paso := range pasos {
			if err := dar(ctx, pool, paso); err != nil {
				return fmt.Errorf("%s: %w", paso.Nombre, err)
			}
		}
		return nil
	})
}

func dar(ctx context.Context, pool *pgxpool.Pool, paso Paso) error {
	falta, err := paso.Falta(ctx, pool)
	if err != nil || !falta {
		return err
	}
	solo, err := candado.Intentar(ctx, pool, candadoEnMarcha)
	if err != nil {
		return err
	}
	if solo == nil {
		return ErrRequiereCorte
	}
	solo.Soltar(ctx)
	return paso.Aplicar(ctx, pool)
}

// EnMarcha anuncia que este proceso atiende, para que ninguna versión posterior migre algo incompatible por debajo de él.
// Mantiene el anuncio hasta que venza ctx (lo repone si PostgreSQL se reinicia).
func EnMarcha(ctx context.Context, pool *pgxpool.Pool) error {
	c, err := candado.Compartido(ctx, pool, candadoEnMarcha)
	if err != nil {
		return err
	}
	go func() {
		defer func() { c.Soltar(context.WithoutCancel(ctx)) }()
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			if c != nil && c.Vivo(ctx) {
				continue
			}
			c.Soltar(ctx)
			if c, err = candado.Compartido(ctx, pool, candadoEnMarcha); err != nil {
				slog.Warn("migraciones: no se pudo reponer el anuncio de proceso en marcha", "error", err)
			}
		}
	}()
	return nil
}

func aplicar(ctx context.Context, pool *pgxpool.Pool, p Pendientes) error {
	if err := gooseUp(ctx, pool, p.Goose); err != nil {
		return err
	}
	if len(p.River) > 0 {
		if err := riverUp(ctx, pool); err != nil {
			return err
		}
	}
	return ponerTimbre(ctx, pool)
}

// riverUp aplica las de River en conexiones aparte, con el mismo plazo de bloqueo que las de jighub.
func riverUp(ctx context.Context, pool *pgxpool.Pool) error {
	cfg := pool.Config()
	cfg.MinConns = 0
	antes := cfg.AfterConnect
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		if antes != nil {
			if err := antes(ctx, c); err != nil {
				return err
			}
		}
		_, err := c.Exec(ctx, ponerPlazo("SET"))
		return err
	}
	aparte, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return fmt.Errorf("migraciones de river: %w", err) // idioma: no, para quien opera el servidor
	}
	defer aparte.Close()
	m, err := rivermigrate.New(riverpgxv5.New(aparte), nil)
	if err != nil {
		return fmt.Errorf("migraciones de river: %w", err) // idioma: no, para quien opera el servidor
	}
	return sinEstorbar(ctx, "migraciones de river", func() error { // idioma: no, para quien opera el servidor
		_, err := m.Migrate(ctx, rivermigrate.DirectionUp, nil)
		return err
	})
}

// ponerPlazo es la orden que pone el plazo de bloqueo; como es SET o SET LOCAL.
func ponerPlazo(como string) string {
	return fmt.Sprintf("%s lock_timeout = %d", como, migcheck.PlazoBloqueo.Milliseconds())
}

// sinEstorbar repite el paso mientras no consiga un candado. Lo que falló se deshizo (o la migración sin transacción está
// escrita para repetirse).
func sinEstorbar(ctx context.Context, que string, paso func() error) error {
	for i := 1; ; i++ {
		err := paso()
		if err == nil {
			return nil
		}
		// 55P03: venció lock_timeout; 40P01: abrazo mortal.
		var pe *pgconn.PgError
		if !errors.As(err, &pe) || pe.Code != "55P03" && pe.Code != "40P01" {
			return fmt.Errorf("%s: %w", que, err)
		}
		if i == intentos {
			return fmt.Errorf("%s: no se consiguió el candado de una tabla en %d intentos y este paso no se aplicó (los anteriores sí). "+ // idioma: no, para quien opera el servidor
				"Alguna transacción abierta la retiene (un respaldo, un informe, una sesión de psql olvidada): búscala con "+ // idioma: no
				"`SELECT pid, usename, state, now() - xact_start AS abierta, left(query, 100) FROM pg_stat_activity "+ // idioma: no
				"WHERE xact_start IS NOT NULL ORDER BY xact_start`, espera a que termine o ciérrala con `SELECT pg_terminate_backend(pid)` "+ // idioma: no
				"y vuelve a arrancar jighub, que sigue donde quedó: %w", que, intentos, err) // idioma: no
		}
		slog.Warn("migraciones: una tabla está ocupada; se reintenta", "intento", i, "de", intentos, "error", pe.Message)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pausaIntentos):
		}
	}
}

// revisaOrganizacion dice si la migración es una de las que empezaron a comprobar la organización de una fila (contra su padre,
// contra su proyecto): las filas descuadradas de antes siguen como estaban y se dicen una vez, al aplicarlas.
func revisaOrganizacion(migracion string) bool {
	return strings.HasPrefix(migracion, "20261231887200_") || strings.HasPrefix(migracion, "20261231887300_")
}

// Descuadre es una tabla (o tabla.columna de proyecto) con filas cuya organización no es la de su fila padre o su proyecto.
type Descuadre struct {
	Tabla string
	Filas int64
}

// Descuadres cuenta esas filas en toda la instalación, sin mirar su contenido ni cambiar nada.
func Descuadres(ctx context.Context, pool *pgxpool.Pool) ([]Descuadre, error) {
	rows, err := pool.Query(rls.Maintenance(ctx, "comprobación: filas cuya organización no es la de su fila padre"), // idioma: no, para quien opera el servidor
		"SELECT tabla, filas FROM jighub_rls_descuadres() UNION ALL SELECT tabla, filas FROM jighub_proyecto_descuadres()")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Descuadre])
}

func avisarDescuadres(ctx context.Context, pool *pgxpool.Pool) {
	d, err := Descuadres(ctx, pool)
	if err != nil {
		slog.Error("migraciones: no se pudo comprobar la organización de las filas", "error", err)
		return
	}
	for _, t := range d {
		slog.Warn("migraciones: hay filas cuya organización no es la de su fila padre o la de su proyecto; no se han tocado", "tabla", t.Tabla, "filas", t.Filas)
	}
}

// conPlazo pone el plazo de bloqueo en la conexión con la que goose migra y lo quita al devolverla al pool.
type conPlazo struct{}

func (conPlazo) SessionLock(ctx context.Context, c *sql.Conn) error {
	_, err := c.ExecContext(ctx, ponerPlazo("SET"))
	return err
}

func (conPlazo) SessionUnlock(ctx context.Context, c *sql.Conn) error {
	_, err := c.ExecContext(ctx, "RESET lock_timeout")
	return err
}

// gooseUp aplica las pendientes una a una: así cada una empieza con el plazo de bloqueo puesto, aunque la anterior lo
// haya cambiado, y tiene sus propios intentos.
func gooseUp(ctx context.Context, pool *pgxpool.Pool, pendientes []string) error {
	if len(pendientes) == 0 {
		return nil
	}
	sqlDB := stdlib.OpenDBFromPool(pool)
	defer sqlDB.Close()
	// Varias sesiones añaden migraciones con nombre por fecha y hora: una puede entrar con número menor que otra ya aplicada.
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS, goose.WithAllowOutofOrder(true), goose.WithSessionLocker(conPlazo{}))
	if err != nil {
		return fmt.Errorf("migraciones: %w", err)
	}
	for _, nombre := range pendientes {
		v, err := goose.NumericComponent(nombre)
		if err != nil {
			return fmt.Errorf("migraciones: %w", err)
		}
		if err := sinEstorbar(ctx, "migraciones", func() error {
			_, err := provider.ApplyVersion(ctx, v, true)
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}
