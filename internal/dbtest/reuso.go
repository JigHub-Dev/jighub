package dbtest

// Crear y borrar una base son miles de archivos y un punto de control de todo el servidor: con varias sesiones a la vez se crean
// más deprisa de lo que se borran y llenan el disco. En el servidor desechable (el de scripts/jig/pg.sh), la copia de una
// prueba que pasó sin tocar el esquema se vacía y la toma la siguiente, de este proceso o de otro. Las demás se borran.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	maxLibres = 16  // por plantilla
	maxUsos   = 100 // los índices guardan sus páginas ya vacías: pasado esto se estrena copia
)

var formaLibre = regexp.MustCompile(`^jighub_libre_[0-9a-f]{16}_[0-9a-f]{8}$`)

// estado es cómo estaba una copia recién hecha, a lo que hay que devolverla. Mientras está libre va en el comentario de la base.
type estado struct {
	Usada      int64                `json:"usada"`
	Usos       int                  `json:"usos"`
	Semillas   map[string]string    `json:"semillas"`   // tabla con filas en la plantilla → esas filas, en JSON
	Secuencias map[string]secuencia `json:"secuencias"` // todas, como estaban
	huella     string               // los catálogos tal como se entregó
}

type secuencia struct {
	Ultimo int64 `json:"n"`
	Dado   bool  `json:"dado"` // si ya entregó ese número
}

func leerEstado(nota string) (estado, bool) {
	var e estado
	err := json.Unmarshal([]byte(nota), &e)
	return e, err == nil && e.Usada > 0
}

// huella cambia si el esquema o los permisos quedan distintos, o si se tocó algo que ya estaba: cada cambio deja en los
// catálogos filas de menos o filas nuevas. Solo pasa lo que se creó y se quitó entero. Los datos de las tablas no la tocan.
var consultaHuella = func() string {
	var partes []string
	for _, c := range strings.Fields("class attribute attrdef constraint index trigger rewrite proc type namespace policy inherits " +
		"description default_acl extension event_trigger publication statistic_ext collation operator opclass cast enum " +
		"largeobject_metadata") {
		partes = append(partes, "(SELECT count(*) || ':' || coalesce(max(xmin::text::bigint), 0) FROM pg_"+c+")")
	}
	partes = append(partes,
		"(SELECT concat(datacl::text, datconnlimit) FROM pg_database WHERE datname = current_database())",
		"(SELECT coalesce(string_agg(concat(setrole, setconfig::text), ',' ORDER BY setrole), '') FROM pg_db_role_setting"+
			" WHERE setdatabase = (SELECT oid FROM pg_database WHERE datname = current_database()))")
	return "SELECT concat_ws(' ', " + strings.Join(partes, ", ") + ")"
}()

// superusuario entra en database como postgres: vaciar tiene que saltarse la RLS y los disparadores.
func superusuario(ctx context.Context, url, database string) (*pgx.Conn, error) {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	cfg.User, cfg.Password, cfg.Database = "postgres", "", database
	return pgx.ConnectConfig(ctx, cfg)
}

var (
	reusoUnaVez sync.Once
	reusoHay    bool
)

// reusable dice si en este servidor se reaprovechan las copias: desechable y con su superusuario a mano.
func reusable(ctx context.Context, url string) bool {
	reusoUnaVez.Do(func() {
		conn, err := superusuario(ctx, url, "postgres")
		if err != nil {
			return
		}
		defer conn.Close(ctx)
		reusoHay = desechable(ctx, conn)
	})
	return reusoHay
}

func prefijoLibre(plantilla string) string {
	return "jighub_libre_" + strings.TrimPrefix(plantilla, "jighub_plantilla_") + "_"
}

// tomar cambia el nombre de una copia libre por el dado. Si otro proceso se la lleva antes, prueba con la siguiente.
func tomar(ctx context.Context, admin *pgx.Conn, prefijo, name string) bool {
	rows, err := admin.Query(ctx, "SELECT datname FROM pg_database WHERE starts_with(datname, $1) ORDER BY random()", prefijo)
	if err != nil {
		return false
	}
	libres, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return false
	}
	for _, libre := range libres {
		if _, err := admin.Exec(ctx, "ALTER DATABASE "+libre+" RENAME TO "+name); err == nil {
			return true
		}
	}
	return false
}

// preparar anota cómo está la copia que se va a entregar.
func preparar(ctx context.Context, url, name string) (*estado, error) {
	conn, err := superusuario(ctx, url, name)
	if err != nil {
		return nil, err
	}
	defer conn.Close(ctx)
	var nota string
	if err := conn.QueryRow(ctx, "SELECT coalesce(shobj_description(oid, 'pg_database'), '') FROM pg_database WHERE datname = $1", name).Scan(&nota); err != nil {
		return nil, err
	}
	e, ok := leerEstado(nota)
	if !ok { // recién copiada de la plantilla
		e = estado{Semillas: map[string]string{}, Secuencias: map[string]secuencia{}}
		llenas, err := usadas(ctx, conn)
		if err != nil {
			return nil, err
		}
		for _, t := range llenas {
			if e.Semillas[t], err = filas(ctx, conn, t); err != nil {
				return nil, err
			}
		}
		if e.Secuencias, err = secuencias(ctx, conn); err != nil {
			return nil, err
		}
	}
	err = conn.QueryRow(ctx, consultaHuella).Scan(&e.huella)
	return &e, err
}

// usadas son las tablas que ya no están como recién creadas: ocupan algo o tienen estadísticas. Se mira el tamaño y no las
// filas, que cuesta una sola consulta para todas y cuenta también las borradas.
func usadas(ctx context.Context, conn *pgx.Conn) ([]string, error) {
	rows, err := conn.Query(ctx, `SELECT oid::regclass::text FROM pg_class
		WHERE relkind IN ('r', 'm') AND relnamespace = $1::regnamespace AND (pg_relation_size(oid) > 0 OR reltuples >= 0 OR oid IN (SELECT starelid FROM pg_statistic)) ORDER BY 1`, schema)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// filas son las de una tabla, en el orden en que están: para saber si una semilla cambió y para volver a ponerla.
func filas(ctx context.Context, conn *pgx.Conn, table string) (string, error) {
	var out string
	err := conn.QueryRow(ctx, "SELECT coalesce(json_agg(t)::text, '[]') FROM "+table+" t").Scan(&out)
	return out, err
}

// secuencias es cómo está cada una. pg_sequences no vale: calla las que se pusieron a un número que aún no han dado.
func secuencias(ctx context.Context, conn *pgx.Conn) (map[string]secuencia, error) {
	var consulta string
	if err := conn.QueryRow(ctx, `SELECT coalesce(string_agg(format('SELECT %L, last_value, is_called FROM %I.%I',
		format('%I.%I', schemaname, sequencename), schemaname, sequencename), ' UNION ALL '), '') FROM pg_sequences`).Scan(&consulta); err != nil || consulta == "" {
		return map[string]secuencia{}, err
	}
	rows, err := conn.Query(ctx, consulta)
	if err != nil {
		return nil, err
	}
	out := map[string]secuencia{}
	var name string
	var q secuencia
	_, err = pgx.ForEachRow(rows, []any{&name, &q.Ultimo, &q.Dado}, func() error { out[name] = q; return nil })
	return out, err
}

var errCambiada = errors.New("la copia cambió más que sus datos")

// devolver deja la copia como recién hecha y libre para la siguiente prueba; si no puede, la borra.
func devolver(ctx context.Context, url, base, name, prefijo, sufijo string, e *estado) {
	admin, err := superusuario(ctx, url, "postgres")
	if err != nil {
		drop(ctx, url, name)
		return
	}
	defer admin.Close(ctx)
	// Primero se cambia el nombre: lo que la prueba dejara corriendo no vuelve a conectar con la copia que tomará otra.
	paso := base + "_t_" + sufijo
	_, _ = admin.Exec(ctx, "SELECT pg_terminate_backend(pid, 5000) FROM pg_stat_activity WHERE datname = $1", name)
	if _, err := admin.Exec(ctx, "ALTER DATABASE "+name+" RENAME TO "+paso); err != nil {
		drop(ctx, url, name)
		return
	}
	var libres int
	err = admin.QueryRow(ctx, "SELECT count(*) FROM pg_database WHERE starts_with(datname, $1)", prefijo).Scan(&libres)
	if err == nil && libres < maxLibres && e.Usos+1 < maxUsos {
		if err = vaciar(ctx, url, paso, e); err == nil {
			if _, err = admin.Exec(ctx, "ALTER DATABASE "+paso+" RENAME TO "+prefijo+sufijo[len(sufijo)-8:]); err == nil {
				return
			}
		}
	}
	drop(ctx, url, paso)
}

// vaciar deja los datos, las secuencias y las estadísticas como en la plantilla. Se niega si cambió algo más.
func vaciar(ctx context.Context, url, name string, e *estado) error {
	conn, err := superusuario(ctx, url, name)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	var huella string
	if err := conn.QueryRow(ctx, consultaHuella).Scan(&huella); err != nil {
		return err
	}
	if huella != e.huella {
		return errCambiada
	}
	// Sin claves ajenas ni disparadores: el orden de borrado no importa y lo de solo alta también se va.
	if _, err := conn.Exec(ctx, "SET session_replication_role = replica"); err != nil {
		return err
	}
	llenas, err := usadas(ctx, conn)
	if err != nil {
		return err
	}
	var borrar, tablas, cambiadas []string
	for _, t := range llenas {
		if _, semilla := e.Semillas[t]; !semilla {
			borrar, tablas = append(borrar, "DELETE FROM ONLY "+t), append(tablas, t)
		}
	}
	for t, antes := range e.Semillas {
		ahora, err := filas(ctx, conn, t)
		if err != nil {
			return err
		}
		if ahora != antes {
			borrar, tablas, cambiadas = append(borrar, "DELETE FROM ONLY "+t), append(tablas, t), append(cambiadas, t)
		}
	}
	if len(tablas) > 0 {
		if _, err := conn.Exec(ctx, strings.Join(borrar, "; ")); err != nil {
			return err
		}
		// VACUUM devuelve las páginas, y va solo: no admite transacción.
		if _, err := conn.Exec(ctx, "VACUUM "+strings.Join(tablas, ", ")); err != nil {
			return err
		}
		for _, t := range cambiadas {
			if _, err := conn.Exec(ctx, "INSERT INTO "+t+" OVERRIDING SYSTEM VALUE SELECT * FROM json_populate_recordset(NULL::"+t+", $1::json)", e.Semillas[t]); err != nil {
				return err
			}
			if ahora, err := filas(ctx, conn, t); err != nil || ahora != e.Semillas[t] {
				return errors.Join(errCambiada, err)
			}
		}
		// Como recién copiada también para el planificador, que distingue una tabla vacía de una nunca mirada.
		const suyas = `(SELECT unnest($1::text[])::regclass UNION SELECT indexrelid FROM pg_index WHERE indrelid = ANY($1::text[]::regclass[]))`
		if _, err := conn.Exec(ctx, "UPDATE pg_class SET reltuples = -1, relpages = 0, relallvisible = 0 WHERE oid IN "+suyas+" AND relkind <> 'i'", tablas); err != nil {
			return err
		}
		if _, err := conn.Exec(ctx, "DELETE FROM pg_statistic WHERE starelid IN "+suyas, tablas); err != nil {
			return err
		}
	}
	ahora, err := secuencias(ctx, conn)
	if err != nil {
		return err
	}
	for name, q := range ahora {
		if antes := e.Secuencias[name]; q != antes {
			if _, err := conn.Exec(ctx, "SELECT setval($1::regclass, $2, $3)", name, antes.Ultimo, antes.Dado); err != nil {
				return err
			}
		}
	}
	// No se entrega sin comprobarlo: si algo sigue distinto, se tira la copia.
	quedan, err := usadas(ctx, conn)
	if err != nil {
		return err
	}
	for _, t := range quedan {
		if _, semilla := e.Semillas[t]; !semilla {
			return fmt.Errorf("%w: %s sigue usada", errCambiada, t)
		}
	}
	if ahora, err = secuencias(ctx, conn); err != nil || !maps.Equal(ahora, e.Secuencias) {
		return errors.Join(errCambiada, err)
	}
	if _, err := conn.Exec(ctx, "SELECT pg_stat_reset()"); err != nil {
		return err
	}
	libre := *e
	libre.Usos, libre.Usada = e.Usos+1, time.Now().Unix()
	nota, err := json.Marshal(libre)
	if err != nil {
		return err
	}
	_, err = conn.Exec(ctx, fmt.Sprintf("COMMENT ON DATABASE %s IS '%s'", name, strings.ReplaceAll(string(nota), "'", "''")))
	return err
}
