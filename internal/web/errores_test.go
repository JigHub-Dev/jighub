package web_test

import "testing"

// La página de error siempre ofrece una salida: sin cuenta, buscar proyectos o entrar; dentro de un proyecto visible, volver a él.
func TestPaginaDeErrorOfreceSalida(t *testing.T) {
	e := newEnv(t)
	expect(t, e.get(t, "/equipo/no-existe/"), 404, "Buscar proyectos", "Entrar")
	e.login(t)
	e.get(t, "/proyectos")
	expect(t, e.get(t, "/equipo/jig/no-existe"), 404, "Volver a proyectos", "Volver a jig", `href="/equipo/jig/"`)
}
