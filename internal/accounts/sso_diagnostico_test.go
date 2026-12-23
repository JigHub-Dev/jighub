package accounts_test

import (
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/auth"
)

// Los motivos que de verdad se guardan tienen una pista de qué revisar.
func TestPistasDeEntradaSSORechazada(t *testing.T) {
	for reason, want := range map[string]string{
		auth.ErrSSONoEmail.Error():                                   "atributo de correo",
		auth.ErrSSOEmailUnverif.Error():                              "verificado en tu proveedor",
		auth.ErrSSODomain.Error():                                    "admitido en la conexión",
		auth.ErrSSONotProvisioned.Error():                            "alta al primer acceso",
		auth.ErrSSOEmailTaken.Error():                                "vincular su cuenta",
		`el proveedor no aceptó el código: oauth2: "invalid_client"`: "client ID o el secreto",
		"la audiencia de la aserción no es el entityID de jighub para esta organización": "audiencia",
		"el Recipient de la aserción no es la dirección de retorno (ACS) de jighub":      "ACS",
		"la firma no corresponde a ninguno de los certificados del proveedor":            "certificado de firma",
	} {
		if got := (accounts.SSOFailure{Reason: reason}).Hint(); !strings.Contains(got, want) {
			t.Errorf("%q: pista %q, quería algo con %q", reason, got, want)
		}
	}
	if (accounts.SSOFailure{Reason: "otra cosa"}).Hint() != "" {
		t.Error("inventó una pista")
	}
}
