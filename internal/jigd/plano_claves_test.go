package jigd

import (
	"strings"
	"testing"
)

// El rechazo de jig por un archivo de claves dice qué es y cómo seguir: «elige otro nombre» no bastaba para un .env.
func TestClavesBloqueadasDicenComoSeguir(t *testing.T) {
	got := Plain(&Error{Code: "BlockedPath", Message: "blocked by security rules and not ignored: .env"})
	for _, want := range []string{"No entró nada", "claves o contraseñas", ".env.example"} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en %q", want, got)
		}
	}
}
