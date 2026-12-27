package db

import (
	"context"
	"errors"
	"net"
	"strings"
	"syscall"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// Quien instala ve qué ajuste mirar, y nunca la contraseña de la dirección.
func TestMensajesDeConexion(t *testing.T) {
	const clave = "s3creta-larga"
	_, err := Connect(context.Background(), "postgres://jighub:"+clave+"#x/y@localhost:5432/jighub")
	if err == nil || !strings.Contains(err.Error(), "JIGHUB_DATABASE_URL") || strings.Contains(err.Error(), clave) {
		t.Fatalf("dirección mal escrita: %v", err)
	}
	t.Setenv("JIGHUB_DATABASE_URL", "postgres://jighub@db/jighub")
	for _, c := range []struct {
		err  error
		dice string
	}{
		{&pgconn.PgError{Code: "28P01"}, "contraseña"},
		{&pgconn.PgError{Code: "3D000"}, "no existe"},
		{&net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, "no hay nada escuchando"},
		{&net.DNSError{Err: "no such host", Name: "db"}, "no se encuentra el host"},
	} {
		got := noResponde(c.err)
		if !strings.Contains(got.Error(), c.dice) || !errors.Is(got, c.err) || strings.Contains(got.Error(), "no está puesta") {
			t.Errorf("%v: %v", c.err, got)
		}
	}
	t.Setenv("JIGHUB_DATABASE_URL", "")
	if got := noResponde(errors.New("x")); !strings.Contains(got.Error(), "JIGHUB_DATABASE_URL no está puesta") {
		t.Errorf("sin la variable: %v", got)
	}
}

func TestExplainPermisos(t *testing.T) {
	for _, c := range []struct{ code, msg, dice string }{
		{"42501", "permission denied for schema public", "OWNER TO"},
		{"42P01", `relation "users" does not exist`, "jighub admin migrar"},
	} {
		if got := Explain(&pgconn.PgError{Code: c.code, Message: c.msg}); !strings.Contains(got.Error(), c.dice) {
			t.Errorf("%s: %v", c.code, got)
		}
	}
	rls := &pgconn.PgError{Code: "42501", Message: "new row violates row-level security policy"}
	if got := Explain(rls); got != error(rls) {
		t.Errorf("una fila que la RLS rechaza no es un permiso que dar: %v", got)
	}
}
