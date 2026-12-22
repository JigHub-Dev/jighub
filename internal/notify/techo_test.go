package notify_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/notify"
)

// Los tokens de una aplicación que una organización aprobó sin instalar siguen viendo los avisos de la cuenta.
func TestAprobacionSinInstalarNoOcultaLosAvisosDeLaCuenta(t *testing.T) {
	r := notify.NewReader(nil)
	org, other := uuid.New(), uuid.New()
	shows := func(ceilings map[uuid.UUID]authz.Ceiling) bool {
		actor := authz.Actor{ID: uuid.New(), Token: &authz.TokenScope{Ceilings: ceilings}}
		return r.ShowsToToken(context.Background(), actor, string(notify.KindSecurity), nil, nil)
	}
	approved := map[uuid.UUID]authz.Ceiling{org: {ScopesOnly: true}}
	if !shows(approved) {
		t.Error("con solo una aprobación, los avisos de la cuenta se ven")
	}
	if len(approved) != 1 {
		t.Error("el mapa del token no se toca")
	}
	installed := map[uuid.UUID]authz.Ceiling{org: {ScopesOnly: true}, other: {}}
	if shows(installed) {
		t.Error("con una instalación que acota, no")
	}
	if len(installed) != 2 {
		t.Error("el mapa del token no se toca")
	}
}
