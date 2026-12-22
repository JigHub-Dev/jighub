package issueload

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"jighub/internal/accounts"
	"jighub/internal/issuefile"
	"jighub/internal/md"
	"jighub/internal/quota"
)

// Lo que volvería a salir igual se rechaza del todo; lo pasajero se reintenta.
func TestQueFallosSonFijos(t *testing.T) {
	ctx := context.Background()
	for _, err := range []error{&pgconn.PgError{Code: "23505"}, &pgconn.PgError{Code: "22021"}, md.ErrUnreadable, &quota.Exceeded{}} {
		if _, ok := fixed(ctx, err); !ok {
			t.Errorf("%T %v: debería ser fijo", err, err)
		}
	}
	for _, err := range []error{errors.New("se cortó la conexión"), &pgconn.PgError{Code: "40001"}, md.ErrUnavailable, context.Canceled} {
		if _, ok := fixed(ctx, err); ok {
			t.Errorf("%v: se reintenta", err)
		}
	}
	late, cancel := context.WithDeadline(ctx, time.Now().Add(-time.Second))
	defer cancel()
	if _, ok := fixed(late, late.Err()); !ok {
		t.Error("el plazo vencido es fijo")
	}
}

// Un proyecto en su tope de texto, con todos los demás topes llenos, tiene que caber descomprimido: el archivo lleva además los
// datos de cada línea (y lo importado gana el pie de quién lo escribió).
func TestUnProyectoLlenoCabeDescomprimido(t *testing.T) {
	l := issuefile.DefaultLimits
	around := int64(l.Issues)*600 + int64(l.Comments)*400 + int64(l.Events)*250 + int64(l.Changes)*80
	if need := int64(accounts.ProjectText) + around; l.TotalBytes < need {
		t.Fatalf("descomprimido admite %d MiB y un proyecto lleno pide %d", l.TotalBytes>>20, need>>20)
	}
}
