package obs

import (
	"strings"
	"testing"
)

func TestElRegistroNoLlevaSecretosDeJighub(t *testing.T) {
	secreto := "jh_pat_" + strings.Repeat("Ab3", 14)
	if got := Redact("no se pudo leer «" + secreto + "»"); strings.Contains(got, secreto) {
		t.Errorf("registro: %q", got)
	}
}
