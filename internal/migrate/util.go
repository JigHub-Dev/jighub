package migrate

import (
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func itoa(n int) string { return strconv.Itoa(n) }

func tstz(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }
