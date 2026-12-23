package onboarding_test

import (
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/onboarding"
)

// porRed es el jigd de la prueba diciendo que se le habla por red, que es cuando acepta tokens de fuera.
type porRed struct{ onboarding.Jigd }

func (porRed) CanStream() bool { return true }

// Borrado un proyecto con jig por red, otro no puede tomar su nombre mientras vivan los tokens del primero.
func TestBorrarPorRedDejaElNombreEnEspera(t *testing.T) {
	e := newEnv(t)
	in := onboarding.NewProject{Org: e.org, Name: "relevo", Visibility: authz.VisPrivate}
	p, err := e.svc.Create(e.ctx, e.caller(e.owner), in)
	if err != nil {
		t.Fatal(err)
	}
	seen := e.visto(p)
	e.svc.JD = porRed{e.svc.JD}
	if _, err := e.svc.Delete(e.ctx, e.caller(e.owner), p, "relevo", seen); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.Create(e.ctx, e.caller(e.owner), in)
	if accounts.KindOf(err) != accounts.KindConflict || !strings.Contains(err.Error(), "se borró hace unos minutos") {
		t.Fatalf("el nombre debía esperar: %v", err)
	}
}
