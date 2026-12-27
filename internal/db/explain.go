package db

import (
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

// tooManyConnections es el SQLSTATE de PostgreSQL cuando no le quedan conexiones: del servidor, del rol o de la base.
const tooManyConnections = "53300"

// Explain antepone a un fallo conocido de la base qué pasó y qué hacer; los demás errores pasan sin tocar.
func Explain(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return err
	}
	switch {
	case pg.Code == tooManyConnections:
	// Una fila que la RLS no deja escribir también es 42501 y no es un permiso que dar.
	case pg.Code == "42501" && !strings.Contains(pg.Message, "row-level security"):
		return fmt.Errorf("el usuario de JIGHUB_DATABASE_URL no tiene permiso en PostgreSQL. "+ // idioma: no
			"Qué hacer: que sea dueño de la base y de su esquema (ALTER DATABASE <base> OWNER TO <usuario>; y dentro de ella, "+ // idioma: no
			"ALTER SCHEMA public OWNER TO <usuario>); si las tablas son de otro rol, usa ese rol: %w", err) // idioma: no
	case pg.Code == "42P01":
		return fmt.Errorf("a la base le falta una tabla. "+ // idioma: no
			"Qué hacer: arranca «jighub serve» o ejecuta «jighub admin migrar», y mira que JIGHUB_DATABASE_URL sea la base de esta instalación: %w", err) // idioma: no
	default:
		return err
	}
	return fmt.Errorf("PostgreSQL no tiene conexiones libres para jighub (SQLSTATE %s: %s). "+ // idioma: no
		"Qué hacer: cierra otros procesos que usen este PostgreSQL (quién las ocupa: "+ // idioma: no
		"psql -d postgres -c 'select datname, count(*) from pg_stat_activity group by 1'), "+
		"baja JIGHUB_DB_MAX_CONNS (jighub abre hasta ese número más 1) "+ // idioma: no
		"o sube max_connections en postgresql.conf y reinicia PostgreSQL: %w", pg.Code, pg.Message, err) // idioma: no
}
