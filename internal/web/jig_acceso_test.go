package web_test

import (
	"strings"
	"testing"

	"jighub/internal/config"
)

// Las órdenes de jig solo salen donde quien las lee puede usarlas: la instalación propia como siempre; la nube, ninguna mientras jigd
// no tenga dirección pública; en cuanto la tiene, instalar y `jig login`.
func TestOrdenesDeJigSegunLaInstalacion(t *testing.T) {
	const jigd = "https://jigd.ejemplo.com"
	const local = "http://127.0.0.1:7080"
	// Cada caso crea su entorno en su subprueba, para que suelte sus conexiones antes del siguiente.
	own := func(t *testing.T) *env { return newEnv(t) }
	cloud := func(public string) func(*testing.T) *env {
		return func(t *testing.T) *env {
			return newCloudEnv(t, func(c *config.Config) { c.JigdPublicURL = public })
		}
	}
	for _, c := range []struct {
		name       string
		env        func(*testing.T) *env
		path       string
		want, deny []string
	}{
		{"propia", own, "/bienvenida", []string{"jig start"}, []string{"llegará pronto", "jig login"}},
		{"propia, ayuda", own, "/ayuda/conectar-jig", []string{"pgrep -fl jigd"}, []string{"llegará pronto"}},
		{"propia, contribuir", own, "/equipo/jig/contribuir", []string{"no da una dirección"}, []string{"transporte de red", "jig login"}},
		{"nube sin dirección", cloud(local), "/bienvenida", []string{"llegará pronto"}, []string{"jig start", "jig login"}},
		{"nube sin dirección, ayuda", cloud(local), "/ayuda/conectar-jig", []string{"llegará pronto"}, []string{"jig start", "jig login", "pgrep"}},
		{"nube sin dirección, máquinas", cloud(local), "/ajustes/maquinas", []string{"llegará pronto"}, []string{"jig login", "jig runner login"}},
		{"nube con dirección", cloud(jigd), "/bienvenida", []string{"/install.sh", "jig login " + jigd}, []string{"llegará pronto", "jig clone"}},
		{"nube con dirección, ayuda", cloud(jigd), "/ayuda/conectar-jig", []string{"/install.sh", "jig login " + jigd}, []string{"llegará pronto", "{{maquina}}"}},
		{"propia, sin guía de la nube", own, "/ayuda", []string{"/ayuda/crear-proyecto"}, []string{"/ayuda/limites", "/ayuda/tu-maquina", "/ayuda/pruebas-propias"}},
		{"nube sin dirección, guía", cloud(local), "/ayuda", []string{"/ayuda/limites", "/ayuda/pruebas-propias"}, []string{"/ayuda/tu-maquina"}},
		{"nube con dirección, guía", cloud(jigd), "/ayuda", []string{"/ayuda/tu-maquina"}, nil},
		{"nube con dirección, tu máquina", cloud(jigd), "/ayuda/tu-maquina", []string{"jig login " + jigd}, []string{"{{servidor}}"}},
		{"nube sin dirección, pruebas", cloud(local), "/ayuda/pruebas-propias", []string{"todavía no deja conectar máquinas"}, []string{"llegará pronto", "jig runner", "{{runner}}"}},
		{"nube con dirección, pruebas", cloud(jigd), "/ayuda/pruebas-propias", []string{"jig runner login " + jigd}, []string{"llegará pronto", "{{runner}}"}},
		{"nube con dirección, máquinas", cloud(jigd), "/ajustes/maquinas", []string{"jig login"}, []string{"llegará pronto"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := c.env(t)
			e.login(t)
			b := expect(t, e.get(t, c.path), 200, c.want...)
			for _, d := range c.deny {
				if strings.Contains(b, d) {
					t.Errorf("%s no debe decir %q", c.path, d)
				}
			}
		})
	}
}
