package dbtest

// Las pruebas cortadas dejan copias y plantillas que nadie borra, y llenan el disco. Cada proceso, al arrancar, quita las que
// sobran en el servidor de pruebas, sea cual sea la base con la que se crearon.

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// Las formas de nombre que genera este paquete (Pool, plantillaActual y la formaLibre de reuso.go). Nada que no case entero se toca.
var (
	formaCopia     = regexp.MustCompile(`^[a-z_][a-z0-9_]*_t_([0-9a-z]{6})_[0-9a-f]{8}$`)
	formaPlantilla = regexp.MustCompile(`^jighub_plantilla_[0-9a-f]{16}$`)
	formaSello     = regexp.MustCompile(`^jighub-dbtest usada ([0-9]{10})$`)
)

const (
	edadMinima           = 30 * time.Minute // ninguna prueba dura tanto
	plantillasQueQuedan  = 5
	selloSeRenuevaPasado = 5 * time.Minute
)

// primeraCopia: ninguna es anterior. Un nombre ajeno que por azar tenga la forma (x_t_backup_deadbeef) cae en otra época.
var primeraCopia = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

type baseHallada struct {
	Nombre string
	OID    uint32 // PostgreSQL los reparte en orden: a mayor OID, base más nueva
	Nota   string // el comentario de la base: en una plantilla, cuándo se usó
	EnUso  bool
}

func sello(t time.Time) string { return "jighub-dbtest usada " + strconv.FormatInt(t.Unix(), 10) }

func leerSello(nota string) (time.Time, bool) {
	m := formaSello.FindStringSubmatch(nota)
	if m == nil {
		return time.Time{}, false
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	return time.Unix(n, 0), err == nil
}

// sobrantes elige qué quitar. De las copias, las que no tienen conexiones y nacieron (lo dice su nombre) hace más de edadMinima.
// De las plantillas quedan las más nuevas; del resto se quita la que no se usa desde hace edadMinima. Una plantilla sin sello
// no tiene edad conocida: se devuelve en porSellar y empieza a contar ahora.
func sobrantes(bases []baseHallada, ahora time.Time, actual string) (quitar, porSellar []string) {
	var plantillas []baseHallada
	var copias []string
	for _, b := range bases {
		if formaPlantilla.MatchString(b.Nombre) {
			plantillas = append(plantillas, b)
			continue
		}
		if formaLibre.MatchString(b.Nombre) { // libre y sin uso reciente: sus migraciones ya no se prueban, o sobra
			if e, ok := leerEstado(b.Nota); !b.EnUso && (!ok || ahora.Sub(time.Unix(e.Usada, 0)) > edadMinima) {
				copias = append(copias, b.Nombre)
			}
			continue
		}
		m := formaCopia.FindStringSubmatch(b.Nombre)
		if m == nil || b.EnUso {
			continue
		}
		n, err := strconv.ParseInt(m[1], 36, 64)
		if born := time.Unix(n, 0); err == nil && born.After(primeraCopia) && ahora.Sub(born) > edadMinima {
			copias = append(copias, b.Nombre)
		}
	}
	slices.SortFunc(plantillas, func(a, b baseHallada) int { return cmp.Compare(b.OID, a.OID) })
	for i, p := range plantillas {
		if i < plantillasQueQuedan || p.Nombre == actual || p.EnUso {
			continue
		}
		usada, ok := leerSello(p.Nota)
		switch {
		case !ok:
			porSellar = append(porSellar, p.Nombre)
		case ahora.Sub(usada) > edadMinima:
			quitar = append(quitar, p.Nombre)
		}
	}
	// Las plantillas van delante: son pocas, y así se borran con el sello recién leído.
	return append(quitar, copias...), porSellar
}

// sellar anota que la plantilla se está usando. Comentar una base espera a las copias que haya en curso, así que solo se
// renueva un sello viejo. Si falla, la prueba sigue: una plantilla sin sello no se quita sin haberlo recibido antes.
func sellar(ctx context.Context, conn *pgx.Conn, name string) {
	var nota string
	err := conn.QueryRow(ctx, "SELECT coalesce(shobj_description(oid, 'pg_database'), '') FROM pg_database WHERE datname = $1", name).Scan(&nota)
	if usada, ok := leerSello(nota); err != nil || (ok && time.Since(usada) < selloSeRenuevaPasado) {
		return
	}
	anotar(ctx, conn, name)
}

func anotar(ctx context.Context, conn *pgx.Conn, name string) {
	_, _ = conn.Exec(ctx, fmt.Sprintf("COMMENT ON DATABASE %s IS '%s'", pgx.Identifier{name}.Sanitize(), sello(time.Now())))
}

// desechable dice si el servidor es de pruebas: corre sin fsync, como el que arranca scripts/jig/pg.sh. Uno de desarrollo, de
// CI o de producción lo tiene encendido, y ahí no se limpia nada.
func desechable(ctx context.Context, conn *pgx.Conn) bool {
	var fsync string
	err := conn.QueryRow(ctx, "SELECT current_setting('fsync')").Scan(&fsync)
	return err == nil && fsync == "off"
}

// limpiarServidor limpia con conexión propia y de uno en uno en todo el servidor.
func limpiarServidor(ctx context.Context, cfg *pgx.ConnConfig, actual string) {
	cfg.Database = "postgres" // un cerrojo consultivo vale dentro de una base: en esta coinciden todos los procesos
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return
	}
	defer conn.Close(ctx)
	var mine bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock(hashtext('jighub-dbtest limpieza'))").Scan(&mine); err != nil || !mine {
		return
	}
	limpiar(ctx, conn, actual)
}

// limpiar quita lo que sobra de las bases del propio rol. Sin FORCE: una con conexiones no se toca. Los fallos se ignoran.
func limpiar(ctx context.Context, conn *pgx.Conn, actual string) {
	if !desechable(ctx, conn) {
		return
	}
	// Sin esperar a una plantilla que otro proceso está copiando.
	if _, err := conn.Exec(ctx, "SET lock_timeout = '2s'"); err != nil {
		return
	}
	rows, err := conn.Query(ctx, `SELECT d.datname AS nombre, d.oid, coalesce(shobj_description(d.oid, 'pg_database'), '') AS nota,
			EXISTS (SELECT FROM pg_stat_activity a WHERE a.datid = d.oid) AS enuso
		FROM pg_database d WHERE d.datdba = (SELECT oid FROM pg_roles WHERE rolname = current_user)`)
	if err != nil {
		return
	}
	bases, err := pgx.CollectRows(rows, pgx.RowToStructByName[baseHallada])
	if err != nil {
		return
	}
	quitar, porSellar := sobrantes(bases, time.Now(), actual)
	for _, name := range porSellar {
		anotar(ctx, conn, name)
	}
	for _, name := range quitar {
		_, _ = conn.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize())
	}
}
