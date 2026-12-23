package issues_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/horario"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// La cola no reparte a un agente fuera de horario, ni cuando pide su responsable por él.
func TestQueueRespectsAgentHours(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	bot, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "nocturno", DisplayName: "Nocturno"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, "UPDATE users SET kind = 'agent', responsible_user_id = $1 WHERE id = $2", e.ana.ID, bot.ID); err != nil {
		t.Fatal(err)
	}
	e.queued(t, 1)
	// El 21 de diciembre de 2026 es lunes.
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	e.svc.Now = func() time.Time { return now }
	if err := e.q.AgentHoursPut(ctx, store.AgentHoursPutParams{AgentID: bot.ID, Timezone: "Etc/UTC", Days: 1 << time.Monday, FromMin: 22 * 60, ToMin: 23 * 60}); err != nil {
		t.Fatal(err)
	}
	var closed *horario.Closed
	var told []time.Time
	e.svc.OnOffHours = func(_ context.Context, _ conv.Project, agent uuid.UUID, until time.Time) {
		if agent == bot.ID {
			told = append(told, until)
		}
	}
	_, err = e.svc.Take(ctx, e.cp, e.taker(t, "nocturno"))
	if !errors.As(err, &closed) || !closed.Until.Equal(time.Date(2026, 12, 21, 22, 0, 0, 0, time.UTC)) {
		t.Fatalf("fuera de horario: %v", err)
	}
	if len(told) != 1 || !told[0].Equal(closed.Until) {
		t.Fatalf("OnOffHours: %v", told)
	}
	now = closed.Until
	var got *issues.Taken
	if got, err = e.svc.Take(ctx, e.cp, e.taker(t, "nocturno")); err != nil || got == nil {
		t.Fatalf("dentro: %v %v", got, err)
	}
}
