package api_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"jighub/internal/authz"
)

// jh verificacion cancelar: un agente con project.settings de un proyecto que mantiene detiene la corrida, y consta a su
// nombre; sin ese permiso o de otro dueño, no llega a jig.
func TestJhVerificacionCancelar(t *testing.T) {
	f := setup(t)
	var cancelled atomic.Int32
	f.withToolsJig(t, func(op string, _ map[string]any) (any, string) {
		if op != "verify_cancel" {
			return nil, "InvalidArgument"
		}
		cancelled.Add(1)
		return map[string]any{"cancelled": true, "phase": "run", "tip": 12, "runs": 1}, ""
	})
	f.botEnCerrado(t, "maintainer")
	base := f.servidor(t)

	sin := jhDe(t, base, f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand, authz.UserRead))
	if code, out := sin("verificacion", "cancelar", "acme/cerrado"); code != 4 {
		t.Errorf("sin project.settings: %d %s", code, out)
	}
	ajeno := jhDe(t, base, f.otroAgente(t))
	if code, out := ajeno("verificacion", "cancelar", "acme/cerrado"); code != 5 {
		t.Errorf("con un agente de otro dueño: %d %s", code, out)
	}
	if n := cancelled.Load(); n != 0 {
		t.Fatalf("llegaron %d cancelaciones a jig sin permiso", n)
	}

	jh := jhDe(t, base, f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectSettings, authz.UserRead))
	if code, out := jh("verificacion", "cancelar", "acme/cerrado"); code != 0 || !strings.Contains(out, "Cancelada la corrida sobre @12.") {
		t.Fatalf("cancelar: %d %s", code, out)
	}
	var n int
	if err := f.pool.QueryRow(context.Background(), "SELECT count(*) FROM audit_events WHERE action = 'project.verify.cancelled' AND actor_id = $1", f.bot.ID).Scan(&n); err != nil || n != 1 {
		t.Errorf("auditoría del agente: %d %v", n, err)
	}
}
