package web_test

import (
	"net/http"
	"strings"
	"testing"

	"jighub/internal/jigd"
)

// Al abrir un cambio sale su mensaje entero, con sus saltos; los correos que traiga, solo a los miembros.
func TestMensajeEnteroDelCambio(t *testing.T) {
	e := newEnv(t)
	const message = "jig 300\n\nporque fallaba\nCo-Authored-By: Claude <aval@ejemplo.test>"
	lastJigd.mu.Lock()
	lastJigd.hook = func(op string, args map[string]any) (any, *jigd.Error, bool) {
		if op != "show" {
			return nil, nil, false
		}
		return map[string]any{"tx": 2, "parent": 1, "agent": "ana", "kind": map[string]any{"type": "land"}, "motive": message, "task": "t", "folder": "f",
			"time_unix_ms": 1797865682778, "files": 0, "links": map[string]any{"in": []any{}, "out": []any{}},
			"agent_says": map[string]any{"motive": message}, "server_saw": map[string]any{}, "changes": []any{}}, nil, true
	}
	lastJigd.mu.Unlock()
	// Sin cuenta solo se ve un proyecto público; el de las pruebas nace privado.
	e.sql(t, `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`)

	visitor := expect(t, e.get(t, "/equipo/jig/cambio/2"), http.StatusOK, `class="cambio-mensaje"`, "porque fallaba\nCo-Authored-By: Claude")
	if strings.Contains(visitor, "aval@ejemplo.test") {
		t.Error("a quien no es miembro le sale el correo")
	}
	e.login(t)
	expect(t, e.get(t, "/equipo/jig/cambio/2"), http.StatusOK, "porque fallaba\nCo-Authored-By", "aval@ejemplo.test")
}
