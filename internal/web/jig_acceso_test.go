package web_test

import (
	"strings"
	"testing"

	"jighub/internal/config"
)

// Las órdenes de jig solo salen donde quien las lee puede usarlas: la instalación propia como siempre; la nube, ninguna mientras falte
// la dirección de jig para la red; en cuanto la tiene, pública o privada, instalar y `jig login`.
func TestOrdenesDeJigSegunLaInstalacion(t *testing.T) {
	const jigd = "https://jigd.ejemplo.com"
	const local = "http://127.0.0.1:7080"
	// Tres instalaciones y en cada una solo se leen páginas: se comparte el entorno en vez de montar uno por caso.
	const own, cloudLocal, cloudPublic = "propia", "nube sin dirección", "nube con dirección"
	envs := map[string]*env{}
	const cloudPrivate, internal = "nube con dirección interna", "https://jig.acme.internal"
	for name, public := range map[string]string{own: "", cloudLocal: local, cloudPublic: jigd, cloudPrivate: internal} {
		if name == own {
			envs[name] = newEnv(t)
		} else {
			envs[name] = newCloudEnv(t, func(c *config.Config) { c.JigdPublicURL = public })
		}
		envs[name].login(t)
	}
	for _, c := range []struct {
		name       string
		env        string
		path       string
		want, deny []string
	}{
		{"propia", own, "/bienvenida", []string{"jig start"}, []string{"llegará pronto", "jig login"}},
		{"propia, ayuda", own, "/ayuda/conectar-jig", []string{"pgrep -fl jigd"}, []string{"llegará pronto"}},
		{"propia, contribuir", own, "/equipo/jig/contribuir", []string{"no da una dirección"}, []string{"transporte de red", "jig login"}},
		{"nube sin dirección", cloudLocal, "/bienvenida", []string{"Falta la dirección de jig"}, []string{"jig start", "jig login"}},
		{"nube sin dirección, ayuda", cloudLocal, "/ayuda/conectar-jig", []string{"Falta la dirección de jig"}, []string{"jig start", "jig login", "pgrep"}},
		{"nube sin dirección, máquinas", cloudLocal, "/ajustes/maquinas", []string{"Falta la dirección de jig"}, []string{"jig login", "jig runner login"}},
		{"nube con dirección", cloudPublic, "/bienvenida", []string{"/install.sh", "jig login " + jigd}, []string{"llegará pronto", "jig clone"}},
		{"nube con dirección, ayuda", cloudPublic, "/ayuda/conectar-jig", []string{"/install.sh", "jig login " + jigd}, []string{"llegará pronto", "{{maquina}}"}},
		{"nube con dirección interna", cloudPrivate, "/bienvenida", []string{"jig login " + internal, "--ca"}, []string{"Falta la dirección de jig"}},
		{"propia, sin guía de la nube", own, "/ayuda", []string{"/ayuda/crear-proyecto"}, []string{`/ayuda/limites"`, "/ayuda/tu-maquina", "/ayuda/pruebas-propias", "/ayuda/empieza-aqui"}},
		{"nube sin dirección, guía", cloudLocal, "/ayuda", []string{`/ayuda/limites"`, "/ayuda/pruebas-propias"}, []string{"/ayuda/tu-maquina", "/ayuda/empieza-aqui"}},
		{"nube con dirección, guía", cloudPublic, "/ayuda", []string{"/ayuda/tu-maquina", "/ayuda/empieza-aqui"}, nil},
		{"nube con dirección, tu máquina", cloudPublic, "/ayuda/tu-maquina", []string{"jig login " + jigd}, []string{"{{servidor}}"}},
		{"nube sin dirección, pruebas", cloudLocal, "/ayuda/pruebas-propias", []string{"Falta la dirección de jig"}, []string{"llegará pronto", "jig runner", "{{runner}}"}},
		{"nube con dirección, pruebas", cloudPublic, "/ayuda/pruebas-propias", []string{"jig runner login " + jigd}, []string{"llegará pronto", "{{runner}}"}},
		{"nube con dirección, máquinas", cloudPublic, "/ajustes/maquinas", []string{"jig login"}, []string{"llegará pronto"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := envs[c.env]
			b := expect(t, e.get(t, c.path), 200, c.want...)
			for _, d := range c.deny {
				if strings.Contains(b, d) {
					t.Errorf("%s no debe decir %q", c.path, d)
				}
			}
		})
	}
}
