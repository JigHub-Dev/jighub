package accounts_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

// Un nombre que jig no admite no se registra: su cierre no se podría confirmar nunca.
func TestElAltaRechazaNombresQueJigNoAdmite(t *testing.T) {
	e := newEnv(t)
	for _, name := range []string{"con espacio", "a/b", ".oculto", "año"} {
		_, err := e.svc.CreateProject(context.Background(), e.alta(e.maint), e.org, "bueno", "Bueno", "", name, authz.VisPrivate)
		wantKind(t, err, accounts.KindInvalid, "nombre de jig "+name)
	}
}
