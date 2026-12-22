package onboarding

import (
	"testing"

	"github.com/google/uuid"
)

// Un turno ocupado por la organización o por la persona deja fuera al siguiente, sin apartar a medias.
func TestTurnoPorOrganizacionYPersona(t *testing.T) {
	org, otra, ana, beto := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	release, ok := takeTurn(org, ana)
	if !ok {
		t.Fatal("el primero tenía que entrar")
	}
	if _, ok := takeTurn(org, beto); ok {
		t.Error("misma organización")
	}
	if _, ok := takeTurn(otra, ana); ok {
		t.Error("misma persona en otra organización")
	}
	libre, ok := takeTurn(otra, beto)
	if !ok {
		t.Fatal("otros tenían que entrar, y los rechazos no dejan plazas apartadas")
	}
	libre()
	release()
	if r, ok := takeTurn(org, ana); !ok {
		t.Error("al soltar vuelve a haber sitio")
	} else {
		r()
	}
}
