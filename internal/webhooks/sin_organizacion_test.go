package webhooks_test

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"jighub/internal/webhooks"
)

// Una parada que no se puede avisar porque falla leer la organización queda en el registro.
func TestSinPoderLeerLaOrganizacionQuedaEnElRegistro(t *testing.T) {
	e := setup(t)
	var log bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	if _, err := e.pool.Exec(e.ctx, "ALTER TABLE organizations RENAME TO organizations_fuera"); err != nil {
		t.Fatal(err)
	}
	webhooks.Bridge{S: e.s}.AgentStateChanged(e.ctx, webhooks.AgentState{Project: &e.p.ID, Reason: webhooks.StopHalted})
	if !strings.Contains(log.String(), "no se pudo leer la organización") {
		t.Errorf("registro: %q", log.String())
	}
}
