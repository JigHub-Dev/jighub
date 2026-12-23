package web_test

import (
	"net/http"
	"strings"
	"testing"

	"jighub/internal/jigd"
)

// La ficha de un cambio subido con jig enseña aparte lo que declara el origen, escapado, y dice qué no se publicó.
func TestFichaDeUnCambioDeclarado(t *testing.T) {
	e := newEnv(t)
	lastJigd.mu.Lock()
	lastJigd.hook = func(op string, args map[string]any) (any, *jigd.Error, bool) {
		if op != "show" {
			return nil, nil, false
		}
		return map[string]any{"tx": 2, "parent": 1, "agent": "ana", "kind": map[string]any{"type": "revert", "of": 1}, "motive": "", "task": "", "folder": "",
			"time_unix_ms": 1797865682778, "files": 0, "links": map[string]any{"in": []any{}, "out": []any{}},
			"agent_says": map[string]any{}, "server_saw": map[string]any{}, "changes": []any{},
			"declared_origin": map[string]any{"project_id": "proyecto-de-origen", "agent_test": nil, "green": "full",
				"check": map[string]any{"command": "<script>x()</script>", "duration_ms": 9}, "zones": []any{}},
			"omitted": []any{"notes", "reason", "task"}}, nil, true
	}
	lastJigd.mu.Unlock()
	e.login(t)
	b := expect(t, e.get(t, "/equipo/jig/cambio/2"), http.StatusOK, "Declarado por el origen, no comprobado aquí",
		"proyecto-de-origen", "&lt;script&gt;x()&lt;/script&gt; en 9 ms", "Verde en el origen", "completo", "no dicho", "reversión de @1",
		"sin archivos publicados", "motivo no publicado", "nota no publicada", "tarea no publicada")
	if strings.Contains(b, "<script>x()") {
		t.Error("lo declarado sale como HTML")
	}
}
