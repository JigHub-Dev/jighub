package web_test

import (
	"context"
	"testing"

	"jighub/internal/config"
	"jighub/internal/politica"
	"jighub/internal/store"
)

// «Clonar» sin sesión sale en un proyecto público con el interruptor encendido y jigd expuesto; apagado, no.
func TestBotonClonarSinCuenta(t *testing.T) {
	exposed := func(c *config.Config) { c.JigdPublicURL = "https://jigd.ejemplo.dev" }
	anon := nube(t, exposed)
	poner := func(key, value string) {
		t.Helper()
		if err := anon.q.SetInstanceSetting(context.Background(), store.SetInstanceSettingParams{Key: key, Value: value}); err != nil {
			t.Fatal(err)
		}
	}
	nada(t, "de fábrica, apagado", expect(t, anon.get(t, "/equipo/jig/"), 200), "jig clone")
	poner(politica.SettingPublicReads, "true")
	nada(t, "sin aplicar en el servidor", expect(t, anon.get(t, "/equipo/jig/"), 200), "jig clone")
	poner(politica.SettingReadsApplied, "true")
	expect(t, anon.get(t, "/equipo/jig/"), 200, "jig clone https://jigd.ejemplo.dev/", `href="/ayuda/clonar-sin-cuenta"`)
	expect(t, anon.get(t, "/ayuda/clonar-sin-cuenta"), 200, "sin cuenta")
	nada(t, "sin jigd expuesto", expect(t, nube(t).get(t, "/equipo/jig/"), 200), "jig clone")
	poner(politica.SettingPublicReads, "false")
	nada(t, "interruptor apagado", expect(t, anon.get(t, "/equipo/jig/"), 200), "jig clone", "clonar-sin-cuenta")
}
