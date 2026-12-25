package store

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

// IsUnique dice si err es «ya hay una fila así» (violación de unicidad).
func IsUnique(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}
