package main

import (
	"strings"
	"testing"
)

func TestElDuenoSabeComoSeguir(t *testing.T) {
	s := ownerNextSteps("https://git.empresa.example/")
	for _, quiero := range []string{"https://git.empresa.example/ajustes/seguridad", "https://git.empresa.example/bienvenida", "passkey", "equipo"} {
		if !strings.Contains(s, quiero) {
			t.Errorf("falta %q en %q", quiero, s)
		}
	}
}
