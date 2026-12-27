package retencion

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/rls"
	"jighub/internal/store"
)

// conservadas son las acciones que no se borran nunca porque jighub decide con ellas: quién puso la visibilidad de un
// proyecto (ListJigdProjectVisibility) y para qué se usó una llave de despliegue (onboarding, retirar importación).
var conservadas = []string{"project.visibility", "project.mirror.enabled", "project.push_mirror.enabled"}

var particion = regexp.MustCompile(`^audit_events_(\d{4})_(\d{2})$`)

// Mes es una partición mensual de la auditoría ya vencida.
type Mes struct {
	Tabla string
	Desde time.Time
}

// Vencidas son los meses de auditoría más viejos que ese plazo: se guardan el mes en curso y los `months` anteriores enteros.
func Vencidas(ctx context.Context, pool *pgxpool.Pool, months int, now time.Time) ([]Mes, error) {
	if months <= 0 {
		return nil, nil
	}
	now = now.UTC()
	cutoff := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -months, 0)
	rows, err := pool.Query(ctx, `SELECT c.relname FROM pg_inherits i JOIN pg_class c ON c.oid = i.inhrelid
		WHERE i.inhparent = 'audit_events'::regclass ORDER BY c.relname`)
	if err != nil {
		return nil, err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	var out []Mes
	for _, name := range names {
		m := particion.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		year, _ := strconv.Atoi(m[1])
		month, _ := strconv.Atoi(m[2])
		if from := time.Date(year, time.Month(month), 1, 0, 0, 0, 0, time.UTC); from.Before(cutoff) {
			out = append(out, Mes{Tabla: name, Desde: from})
		}
	}
	return out, nil
}

// PurgarAuditoria borra los meses vencidos según el plazo vigente y devuelve los que tocó. Cada mes va en su transacción.
func PurgarAuditoria(ctx context.Context, pool *pgxpool.Pool, now time.Time) ([]string, error) {
	ctx = rls.Maintenance(ctx, "retención: borrar la auditoría vencida de toda la instalación") // idioma: no
	months, err := Valor(ctx, store.New(pool), Auditoria, now)
	if err != nil {
		return nil, err
	}
	old, err := Vencidas(ctx, pool, months, now)
	if err != nil {
		return nil, err
	}
	var done []string
	for _, m := range old {
		changed, err := purgarMes(ctx, pool, m.Tabla)
		if err != nil {
			return done, fmt.Errorf("retención: %s: %w", m.Tabla, err) // idioma: no, registro
		}
		if changed {
			done = append(done, m.Tabla)
		}
	}
	return done, nil
}

// purgarMes borra una partición. La auditoría es de solo escritura para filas sueltas; un mes entero vencido se quita con la
// tabla. Si tiene de las que se conservan, se suelta, se deja con solo esas y se vuelve a poner: no pasan otra vez por la
// tabla padre, así que no se reenvían a los destinos de auditoría. table viene del catálogo y encaja en `particion`.
func purgarMes(ctx context.Context, pool *pgxpool.Pool, table string) (bool, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	run := func(sql string, args ...any) error {
		_, err := tx.Exec(ctx, sql, args...)
		return err
	}
	// Sin esperar detrás de una lectura larga: se reintenta en la siguiente pasada.
	if err := run(`SET LOCAL lock_timeout = '3s'`); err != nil {
		return false, err
	}
	// Con las políticas puestas no se verían todas sus filas. Si la transacción se deshace, vuelven.
	if err := run(`ALTER TABLE ` + table + ` DISABLE ROW LEVEL SECURITY`); err != nil {
		return false, err
	}
	var keep, drop bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM `+table+` WHERE action = ANY($1)),
		EXISTS (SELECT 1 FROM `+table+` WHERE action <> ALL($1))`, conservadas).Scan(&keep, &drop); err != nil {
		return false, err
	}
	switch {
	case !keep:
		if err := run(`DROP TABLE ` + table); err != nil {
			return false, err
		}
	case !drop:
		return false, nil // ya quedó con lo que se conserva
	default:
		var bounds string
		if err := tx.QueryRow(ctx, `SELECT pg_get_expr(relpartbound, oid) FROM pg_class WHERE oid = $1::text::regclass`, table).Scan(&bounds); err != nil {
			return false, err
		}
		for _, sql := range []string{
			`ALTER TABLE audit_events DETACH PARTITION ` + table,
			`DROP TRIGGER IF EXISTS audit_events_solo_alta ON ` + table,
		} {
			if err := run(sql); err != nil {
				return false, err
			}
		}
		if err := run(`CREATE TEMP TABLE auditoria_conservada ON COMMIT DROP AS SELECT * FROM `+table+` WHERE action = ANY($1)`, conservadas); err != nil {
			return false, err
		}
		for _, sql := range []string{
			`TRUNCATE ` + table,
			`INSERT INTO ` + table + ` OVERRIDING SYSTEM VALUE SELECT * FROM auditoria_conservada`,
			`ALTER TABLE audit_events ATTACH PARTITION ` + table + ` ` + bounds,
			`SELECT jighub_audit_proteger('` + table + `'::regclass)`,
		} {
			if err := run(sql); err != nil {
				return false, err
			}
		}
	}
	return true, tx.Commit(ctx)
}
