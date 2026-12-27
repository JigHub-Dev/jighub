package web_test

import (
	"testing"

	"jighub/internal/config"
	"jighub/internal/jigd"
)

// Pasado del tope, Ajustes → Espacio dice cuánto es de cada clase, con la copia de git aparte, y cómo bajarla.
func TestAjustesEspacioDiceComoBajarlo(t *testing.T) {
	e := newCloudEnv(t, func(c *config.Config) { c.OwnerStorageMB = 10 })
	e.login(t)
	lastJigd.mu.Lock()
	lastJigd.hook = func(op string, args map[string]any) (any, *jigd.Error, bool) {
		if name, _ := args["project"].(string); op != "usage" || name != "jig" {
			return nil, nil, false
		}
		return map[string]any{"project": "jig", "bytes": 4 << 20, "mirror_bytes": 8 << 20, "used_bytes": 12 << 20, "changes": 3, "quota_bytes": nil}, nil, true
	}
	lastJigd.mu.Unlock()
	expect(t, e.get(t, "/ajustes/espacio"), 200, "Está en el tope", "Se puede leer, clonar, descargar y borrar",
		"Qué ocupa y cómo bajarlo", "copia para git clone 8 MB (solo se va al borrar el proyecto)", "código e historial 4 MB",
		"Solo se va al borrar el proyecto")
}
