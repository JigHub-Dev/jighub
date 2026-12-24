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

func TestConUnaIPNoSeMandaRegistrarUnaPasskey(t *testing.T) {
	s := ownerNextSteps("https://192.168.1.10")
	if strings.Contains(s, "añade una passkey") || !strings.Contains(s, "jighub admin enlace") || !strings.Contains(s, "https://192.168.1.10/bienvenida") {
		t.Errorf("siguientes pasos con una IP: %q", s)
	}
}
