package api_test

import (
	"strings"
	"testing"

	"jighub/internal/authz"
)

// El verde y la reversión por agente de «Estadísticas», por la API y por jh; en un privado, solo quien lo lee.
func TestVerdeYReversiones(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, func(op string, _ map[string]any) (any, string) {
		switch op {
		case "verify_status":
			return map[string]any{"enabled": true, "tip": 3, "green": map[string]any{"tx": 3, "scope": "full", "time_ms": 1797865000000}}, ""
		case "stats":
			return map[string]any{"totals": map[string]any{"entered": 5, "reverted": 1, "reapplied": 1},
				"tables": map[string]any{"agent": map[string]any{"groups": []any{map[string]any{"key": "claude-ana", "entered": 5, "reverted": 1, "reapplied": 1}}}}}, ""
		}
		return nil, "InvalidArgument"
	})
	f.seedTrunk(t, f.priv, 3)
	f.botEnCerrado(t, "contributor")
	base := f.servidor(t)
	token := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.UserRead)

	code, obj, _, _ := f.get("/api/v1/projects/acme/cerrado/stats/reliability?days=7", token)
	if code != 200 || obj["days"] != float64(7) || obj["green_percent"] == nil || obj["red"] != false {
		t.Fatalf("reliability: %d %v", code, obj)
	}
	if rv, _ := obj["reverts"].(map[string]any); rv["reverted"] != float64(1) || len(rv["agents"].([]any)) != 1 || len(rv["models"].([]any)) != 0 {
		t.Errorf("reverts: %v", obj["reverts"])
	}
	code, out := jhDe(t, base, token)("estadisticas", "verde", "acme/cerrado")
	if code != 0 || !strings.Contains(out, "claude-ana") || !strings.Contains(out, "En verde") {
		t.Errorf("jh estadisticas verde: %d %s", code, out)
	}
	ajeno := jhDe(t, base, f.otroAgente(t))
	if code, out := ajeno("estadisticas", "verde", "acme/cerrado"); code != 5 || strings.Contains(out, "claude") {
		t.Errorf("con un agente de otro dueño: %d %s", code, out)
	}
	if code, obj, _, _ := f.get("/api/v1/projects/acme/cerrado/stats/reliability", ""); code != 404 {
		t.Errorf("anónimo en privado: %d %v", code, obj)
	}
}
