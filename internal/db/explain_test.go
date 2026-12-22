package db

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestExplain(t *testing.T) {
	full := fmt.Errorf("la base de datos no responde: %w",
		&pgconn.PgError{Severity: "FATAL", Code: "53300", Message: `too many connections for role "jighub"`})
	got := Explain(full)
	for _, want := range []string{"no tiene conexiones libres", "JIGHUB_DB_MAX_CONNS", "max_connections", `too many connections for role "jighub"`} {
		if !strings.Contains(got.Error(), want) {
			t.Errorf("falta %q en %q", want, got)
		}
	}
	if !errors.Is(got, full) {
		t.Error("se perdió el error original")
	}
	for _, other := range []error{errors.New("otro"), &pgconn.PgError{Code: "28P01", Message: "password"}} {
		if got := Explain(other); got != other {
			t.Errorf("Explain cambió %v por %v", other, got)
		}
	}
}
