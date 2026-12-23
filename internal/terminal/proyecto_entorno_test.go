package terminal

import (
	"testing"
)

func TestElProyectoPuedeVenirDelEntorno(t *testing.T) {
	leida := func(entorno string, orden orden, sueltos ...string) ([]string, error) {
		p := &peticion{e: &Entorno{Var: func(nombre string) string {
			if nombre == variableProyecto {
				return entorno
			}
			return ""
		}}}
		return p.conProyecto(orden, sueltos)
	}
	lista := orden{args: "<org/proyecto>", n: 1}
	ver := orden{args: "<org/proyecto> <número>", n: 2}
	archivo := orden{args: "<org/proyecto> <ruta>", n: 2}
	otra := orden{args: "<organización>", n: 1}
	for _, c := range []struct {
		entorno string
		orden   orden
		sueltos []string
		quiero  []string
	}{
		{"acme/api", lista, nil, []string{"acme/api"}},
		{"acme/api", lista, []string{"acme/web"}, []string{"acme/web"}},
		{"acme/api", ver, []string{"12"}, []string{"acme/api", "12"}},
		{"acme/api", ver, []string{"acme/web", "12"}, []string{"acme/web", "12"}},
		{"acme/api", ver, nil, nil},
		{"acme/api", archivo, []string{"docs/API.md"}, []string{"acme/api", "docs/API.md"}},
		{"acme/api", otra, nil, nil},
		{"", lista, nil, nil},
	} {
		hay, err := leida(c.entorno, c.orden, c.sueltos...)
		if err != nil || len(hay) != len(c.quiero) {
			t.Errorf("%q %v: %v %v", c.entorno, c.sueltos, hay, err)
			continue
		}
		for i := range hay {
			if hay[i] != c.quiero[i] {
				t.Errorf("%q %v: %v", c.entorno, c.sueltos, hay)
			}
		}
	}
	if _, err := leida("sin-barra", lista); err == nil {
		t.Error("un proyecto mal escrito en el entorno no puede pasar")
	}
}
