package api_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

func TestAgentHoursAndLandStatus(t *testing.T) {
	f := setup(t)
	ex := tokens.NewExchanger(f.tok, nil, authz.New(f.q), f.q, "https://hub.example.com", nil)
	ex.Frenos = []tokens.Freno{tokens.FrenoHorario(f.q)}
	f.a.SetEntryGate(ex)
	f.projectRole(t, f.priv, f.bot, "contributor")
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand, authz.UserRead)
	const status, hours = "/api/v1/projects/acme/cerrado/land-status", "/api/v1/agents/claude-ana/hours"

	if code, obj, _ := f.send("GET", status, bot, ""); code != 200 || obj["can_land"] != true {
		t.Fatalf("sin horario: %d %v", code, obj)
	}
	other := (time.Now().UTC().Weekday() + 3) % 7
	if err := f.q.AgentHoursPut(context.Background(), store.AgentHoursPutParams{AgentID: f.bot.ID, Timezone: "Etc/UTC", Days: 1 << other, FromMin: 540, ToMin: 1020}); err != nil {
		t.Fatal(err)
	}
	code, obj, _ := f.send("GET", status, bot, "")
	if code != 200 || obj["can_land"] != false || obj["until"] == nil {
		t.Fatalf("fuera de horario: %d %v", code, obj)
	}
	// Leer sigue.
	if code, _, _ := f.send("GET", "/api/v1/projects/acme/cerrado", bot, ""); code != 200 {
		t.Fatalf("leer: %d", code)
	}
	if code, obj, _ := f.send("GET", hours, bot, ""); code != 200 || obj["can_work_now"] != false || obj["from"] != "09:00" {
		t.Fatalf("su horario: %d %v", code, obj)
	}
	if code, _, _ := f.send("GET", hours, f.token(t, f.ana, f.ana, authz.UserRead), ""); code != 200 {
		t.Fatalf("su responsable: %d", code)
	}
	if code, _, _ := f.send("GET", hours, f.token(t, f.beto, f.beto, authz.UserRead), ""); code != 404 {
		t.Fatalf("otra persona: %d", code)
	}
	// No hay ruta para cambiarlo.
	for _, m := range []string{"PUT", "DELETE", "POST"} {
		if code, _, _ := f.send(m, hours, bot, `{}`); code != 404 && code != 405 {
			t.Errorf("%s: %d", m, code)
		}
	}
}
