package web_test

import "testing"

// Las listas de propuestas y de versiones viven en la base: con jigd caído se pintan igual, con el aviso, y no dan 500.
func TestListasDeLaBaseConJigdCaido(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	lastJigd.down = true
	for _, path := range []string{"/equipo/jig/propuestas", "/equipo/jig/versiones"} {
		expect(t, e.get(t, path), 200, "No podemos leer el código ahora")
	}
}
