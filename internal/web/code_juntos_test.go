package web_test

import (
	"testing"

	"jighub/internal/codesearch/fakejigd"
)

// La historia de un archivo dice qué suele cambiar junto con él: hace falta que coincidan dos veces.
func TestHistoriaDiceQueCambiaJunto(t *testing.T) {
	v := func(motive string, files map[string]string) fakejigd.Version {
		return fakejigd.Version{Agent: "ana", Motive: motive, Task: "t", Files: files}
	}
	e := newBusqEnv(t, fakejigd.Repo{Project: "jig", Versions: []fakejigd.Version{
		v("crea", map[string]string{"a.go": "1", "a_test.go": "1", "una.md": "1", "solo.go": "1"}),
		v("cambia", map[string]string{"a.go": "2", "a_test.go": "2", "una.md": "1", "solo.go": "1"}),
		v("otra", map[string]string{"a.go": "2", "a_test.go": "2", "una.md": "1", "solo.go": "2"}),
	}})
	b := expect(t, e.get(t, "/equipo/jig/historia/a.go"), 200, "Suele cambiar junto con", `href="/equipo/jig/historia/a_test.go"`, "2 de 2 cambios")
	notContain(t, "una sola vez", b, "historia/una.md", "historia/solo.go")
	notContain(t, "con filtros", body(e.get(t, "/equipo/jig/historia/a.go?agente=ana")), "Suele cambiar junto con")
}

// La ficha de un cambio avisa de lo que suele entrar con sus archivos y no entró.
func TestCambioDiceQueFalta(t *testing.T) {
	var versions []fakejigd.Version
	for _, n := range []string{"1", "2", "3"} {
		versions = append(versions, fakejigd.Version{Agent: "ana", Motive: "a la vez", Task: "t", Files: map[string]string{"a.go": n, "a_test.go": n}})
	}
	versions = append(versions, fakejigd.Version{Agent: "ana", Motive: "solo a", Task: "t", Files: map[string]string{"a.go": "4", "a_test.go": "3"}})
	e := newBusqEnv(t, fakejigd.Repo{Project: "jig", Versions: versions})
	expect(t, e.get(t, "/equipo/jig/cambio/4"), 200, "Suele ir con esto y no está", `href="/equipo/jig/historia/a_test.go"`, "3 de 3 veces")
	notContain(t, "no falta nada", body(e.get(t, "/equipo/jig/cambio/3")), "Suele ir con esto")
}
