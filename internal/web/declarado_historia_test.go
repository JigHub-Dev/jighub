package web_test

import (
	"net/http"
	"strings"
	"testing"

	"jighub/internal/jigd"
)

// La historia subida con jig sale en el tronco con su agente de origen, como «declarado» y sin contar como sin probar; una
// reversión declarada se sigue viendo como reversión y lo que deshizo como revertido, y uno sin archivos o sin motivo publicado se dice así.
func TestTroncoDeHistoriaDeclarada(t *testing.T) {
	e := newEnv(t)
	record := func(tx int) map[string]any {
		r := map[string]any{"tx": tx, "parent": tx - 1, "agent": "ana", "kind": map[string]any{"type": "land"}, "motive": "de aquí", "task": "", "folder": "f",
			"time_unix_ms": 1797865682778, "files": 1}
		if tx == 1 {
			r["kind"] = map[string]any{"type": "import"}
		}
		if tx > 3 {
			r["agent"] = "agente-de-origen"
			r["declared_origin"] = map[string]any{"project_id": "p"}
			r["omitted"] = []any{"reason"} // el contrato la pone en el registro, aparte de `declared_origin`
			r["motive"] = ""
		}
		if tx == 5 {
			r["kind"] = map[string]any{"type": "revert", "of": 4}
		}
		if tx == 4 {
			r["files"] = 0
		}
		return r
	}
	lastJigd.mu.Lock()
	lastJigd.hook = func(op string, args map[string]any) (any, *jigd.Error, bool) {
		switch op {
		case "log":
			from, to, limit := int(num(args["from"])), int(num(args["to"])), int(num(args["limit"]))
			out := []map[string]any{}
			for tx := 6; tx >= 1; tx-- {
				if (to == 0 || tx <= to) && tx >= from && (limit == 0 || len(out) < limit) {
					out = append(out, record(tx))
				}
			}
			return map[string]any{"project": "jig", "tip": 6, "records": out}, nil, true
		case "folders":
			return map[string]any{"project": "jig", "tip": 6, "folders": []any{},
				"trunk": map[string]any{"tip": 6, "green": 3, "green_full": 3, "green_scope": "full", "incident": nil, "unfull": 2, "unverified": 2, "verifying": false}}, nil, true
		}
		return nil, nil, false
	}
	lastJigd.mu.Unlock()
	e.login(t)
	b := expect(t, e.get(t, "/equipo/jig/tronco"), http.StatusOK, "agente-de-origen", "declarado", "reversión de @4", "revertido por @5", "sin archivos publicados", "motivo no publicado")
	if strings.Contains(b, "2 sin probar") {
		t.Error("lo declarado cuenta como sin probar")
	}
	if strings.Contains(b, "el servidor lo revirtió") {
		t.Error("una reversión declarada sale como hecha por el servidor")
	}
}
