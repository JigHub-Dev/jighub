package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
)

// Un agente con el permiso no puede leer «tu token no permite»: pediría algo que no sirve.
func TestBusquedasGuardadasDicenAUnAgenteQueSonDePersonas(t *testing.T) {
	f := setup(t)
	f.a.SetCommunity(api.CommunityTools{Pool: f.pool})
	code, o, _ := f.send("GET", "/api/v1/user/saved-searches", f.botEnAbierto(t, authz.ProjectRead, authz.UserCommunity), "")
	e, _ := o["error"].(map[string]any)
	if code != 403 || e["code"] != "people_only" {
		t.Errorf("%d %v", code, o)
	}
	var n int
	if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_events WHERE action = 'access.denied' AND actor_id = $1`, f.bot.ID).Scan(&n); err != nil || n != 1 {
		t.Errorf("la denegación no quedó en la auditoría: %d %v", n, err)
	}
}
