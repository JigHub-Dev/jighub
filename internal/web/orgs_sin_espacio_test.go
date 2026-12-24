package web_test

import (
	"strings"
	"testing"
)

// Sin espacio personal (modo single), /orgs no dice que los proyectos propios salgan sin organización.
func TestOrgsSinEspacioPersonal(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	b := expect(t, e.get(t, "/orgs"), 200, "Cada proyecto se crea dentro de una.")
	if strings.Contains(b, "no hace falta ninguna") {
		t.Error("promete crear proyectos propios sin organización")
	}
}
