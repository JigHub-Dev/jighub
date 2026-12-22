package accounts_test

import (
	"testing"

	"jighub/internal/accounts"
)

func TestImpersonates(t *testing.T) {
	for _, name := range []string{"jighub Soporte", "Admin", "soporte-jighub", "jig hub", "jighubsupport", "adm1n-2", "admin2",
		"Equipo de Soporte", "Administración", "аdmin", "JIGHUB"} {
		if !accounts.Impersonates(name) {
			t.Errorf("%q se hace pasar por jighub", name)
		}
	}
	for _, name := range []string{"Adminson", "Ana Soportelli", "jig", "claude-jig", "Jiménez", "badminton", "Supportan", "Minadmi",
		"admira", "Hubert Jig", "carmen", "团队"} {
		if accounts.Impersonates(name) {
			t.Errorf("%q es un nombre corriente", name)
		}
	}
}
