package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/authz"
)

// Un agente reporta y lee checks con jh y project.checks, y queda en la auditoría; sin el permiso o siendo de otro dueño
// recibe un no.
func TestJhChecksDeAgente(t *testing.T) {
	f := setup(t)
	f.withChecks(t)
	f.seedTrunk(t, f.priv, 2)
	f.botEnCerrado(t, "contributor")
	base := f.servidor(t)
	jh := jhDe(t, base, f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectChecks, authz.UserRead))
	if code, out := jh("check", "publicar", "acme/cerrado", "@2", "ci/build", "success", "--resumen", "412 pruebas"); code != 0 {
		t.Fatalf("publicar: %d %s", code, out)
	}
	for _, orden := range [][]string{{"checks", "acme/cerrado", "@2"}, {"check", "historial", "acme/cerrado", "@2", "ci/build"}} {
		if code, out := jh(orden...); code != 0 || !strings.Contains(out, "412 pruebas") {
			t.Errorf("%v: %d %s", orden, code, out)
		}
	}
	var n int
	if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_events WHERE actor_id = $1 AND token_id IS NOT NULL AND action = 'check.report'`, f.bot.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("auditoría: %d %v", n, err)
	}

	lector := jhDe(t, base, f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand, authz.UserRead))
	if code, out := lector("check", "publicar", "acme/cerrado", "@2", "ci/build", "failure"); code != 4 {
		t.Errorf("sin project.checks: %d %s", code, out)
	}
	ajeno := jhDe(t, base, f.otroAgente(t))
	for _, orden := range [][]string{{"checks", "acme/cerrado", "@2"}, {"check", "historial", "acme/cerrado", "@2", "ci/build"}, {"check", "publicar", "acme/cerrado", "@2", "ci/build", "failure"}} {
		if code, out := ajeno(orden...); code == 0 || strings.Contains(out, "412 pruebas") {
			t.Errorf("%v con un agente de otro dueño: %d %s", orden, code, out)
		}
	}
}
