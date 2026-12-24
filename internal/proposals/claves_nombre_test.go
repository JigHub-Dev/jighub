package proposals

import (
	"testing"

	"jighub/internal/reglaclaves"
)

// Un archivo de claves no llega a propuesta: jig lo rechazaría al unirla.
func TestNoSeProponeUnArchivoDeClaves(t *testing.T) {
	for _, p := range []string{".env", "conf/.env.local", "k/servidor.pem"} {
		if pathName(reglaclaves.Rule{}, p) == "" {
			t.Errorf("%q se admite", p)
		}
	}
	for _, p := range []string{".env.example", "secrets.yaml", "main.go"} {
		if why := pathName(reglaclaves.Rule{}, p); why != "" {
			t.Errorf("%q: %s", p, why)
		}
	}
}
