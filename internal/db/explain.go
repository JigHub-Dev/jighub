package db

import (
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"
)

// tooManyConnections es el SQLSTATE de PostgreSQL cuando no le quedan conexiones: del servidor, del rol o de la base.
const tooManyConnections = "53300"

// Explain antepone a un fallo conocido de la base qué pasó y qué hacer; los demás errores pasan sin tocar.
func Explain(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != tooManyConnections {
		return err
	}
	return fmt.Errorf("PostgreSQL no tiene conexiones libres para jighub (SQLSTATE %s: %s). "+ // idioma: no
		"Qué hacer: cierra otros procesos que usen este PostgreSQL (quién las ocupa: "+ // idioma: no
		"psql -d postgres -c 'select datname, count(*) from pg_stat_activity group by 1'), "+
		"baja JIGHUB_DB_MAX_CONNS (jighub abre hasta ese número más 1) "+ // idioma: no
		"o sube max_connections en postgresql.conf y reinicia PostgreSQL: %w", pg.Code, pg.Message, err) // idioma: no
}
