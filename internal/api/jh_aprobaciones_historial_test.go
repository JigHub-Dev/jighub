package api_test

import (
	"strings"
	"testing"

	"jighub/internal/authz"
)

// «jh aprobaciones» enseña lo pendiente y, con --estado, lo ya decidido con quién lo decidió y por qué, como el historial de la web.
func TestJhAprobacionesDecididas(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, func(op string, _ map[string]any) (any, string) {
		switch op {
		case "approvals":
			return map[string]any{"approvals": []any{
				map[string]any{"id": "A1", "state": "pending", "agent": "bot", "motive": "cambio pendiente", "paths": []any{}, "reasons": []any{}},
				map[string]any{"id": "A2", "state": "rejected", "agent": "bot", "motive": "cambio viejo", "paths": []any{}, "reasons": []any{},
					"decision": map[string]any{"by": "jighub", "human": "ana", "reason": "rompe el cobro", "time_ms": 1797865000000}},
			}}, ""
		case "trunks":
			return map[string]any{"trunks": []any{}}, ""
		}
		return nil, "InvalidArgument"
	})
	f.botEnCerrado(t, "contributor")
	base := f.servidor(t)
	jh := jhDe(t, base, f.token(t, f.bot, f.ana, authz.ProjectRead, authz.UserRead))

	code, out := jh("aprobaciones", "acme/cerrado")
	if code != 0 || !strings.Contains(out, "cambio pendiente") || strings.Contains(out, "cambio viejo") {
		t.Fatalf("pendientes: %d %s", code, out)
	}
	code, out = jh("aprobaciones", "acme/cerrado", "--estado", "rejected")
	if code != 0 || strings.Contains(out, "cambio pendiente") || !strings.Contains(out, "Decidió ana. rompe el cobro") {
		t.Errorf("rechazadas: %d %s", code, out)
	}
	if code, out := jh("aprobaciones", "acme/cerrado", "--estado", "todas"); code != 0 || !strings.Contains(out, "A1") || !strings.Contains(out, "A2") {
		t.Errorf("todas: %d %s", code, out)
	}
	if code, out := jh("aprobaciones", "acme/cerrado", "--estado", "nada"); code == 0 {
		t.Errorf("estado desconocido: %s", out)
	}
	ajeno := jhDe(t, base, f.otroAgente(t))
	if code, out := ajeno("aprobaciones", "acme/cerrado", "--estado", "todas"); code != 5 || strings.Contains(out, "cambio") {
		t.Errorf("con un agente de otro dueño: %d %s", code, out)
	}
}
