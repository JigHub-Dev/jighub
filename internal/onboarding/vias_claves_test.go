package onboarding_test

import (
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/onboarding"
)

// La descripción va al README del primer @N: una clave ahí no entra (censo en internal/escritura/vias_claves_test.go).
func TestViaClaveCrearProyecto(t *testing.T) {
	e := newEnv(t)
	token := "gh" + "p_" + "a1B2c3D4e5F6g7H8i9J0k1L2m3N4o5P6q7R8"
	_, err := e.svc.Create(e.ctx, e.caller(e.owner), onboarding.NewProject{Org: e.org, Name: "con-clave", Visibility: authz.VisPrivate,
		Description: "token = " + token, Initial: onboarding.Initial{Readme: true}})
	if accounts.KindOf(err) != accounts.KindInvalid || strings.Contains(err.Error(), token[4:]) {
		t.Fatalf("con clave: %v", err)
	}
	e.nadaQuedo("con-clave")
}
