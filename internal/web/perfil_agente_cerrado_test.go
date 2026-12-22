package web_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
)

// El perfil de una persona no enseña a los demás un agente suyo ya desactivado, aunque tuviera el perfil público.
func TestPerfilNoMuestraAgenteDesactivado(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "robot", ResponsibleUserID: &ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetUserProfileFlags(ctx, store.SetUserProfileFlagsParams{ID: bot.ID, AgentPublic: true}); err != nil {
		t.Fatal(err)
	}
	anon := &env{h: e.h, q: e.q}
	const link = `href="/u/robot"`
	if b := expect(t, anon.get(t, "/u/ana"), 200); !strings.Contains(b, link) {
		t.Fatalf("un agente público y activo sale en el perfil: %.300s", b)
	}
	if err := e.q.SetUserDisabled(ctx, store.SetUserDisabledParams{ID: bot.ID, DisabledAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	if b := expect(t, anon.get(t, "/u/ana"), 200); strings.Contains(b, link) {
		t.Error("un agente desactivado no se enseña a quien no lo administra")
	}
}
