package claves_test

import (
	"context"
	"errors"
	"testing"

	"jighub/internal/claves"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Cambiar de nombre no convierte en ajena la clave retenida que uno (o su agente) intentó meter.
func TestCambiarDeNombreNoDejaCerrarLoPropio(t *testing.T) {
	s, p, _ := setup(t, map[string]string{"a.go": "package x\n"})
	ctx := context.Background()
	ana := member(t, s, p.OrgID, "ana", "owner")
	bot, err := s.Q.CreateAgent(ctx, store.CreateAgentParams{Handle: "claude-ana", DisplayName: "claude-ana", ResponsibleUserID: &ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetSettings(ctx, p.ID, true, true); err != nil {
		t.Fatal(err)
	}
	// Una la mete ella y otra su agente; las dos quedan retenidas (tx 0: no hay autoría por cuenta que mirar).
	for agent, value := range map[string]string{"ana": fake, bot.Handle + "/revisor": fake[:len(fake)-2] + "07"} {
		in := jigd.LandInput{Project: "jig", Base: 1, Agent: agent, Files: []jigd.LandFile{{Path: "b.go", Content: []byte("var t = \"" + value + "\"")}}}
		if err := s.CheckLand(ctx, in); err == nil {
			t.Fatalf("%s: tenía que retener", agent)
		}
	}
	if _, err := s.Q.RenameUserHandle(ctx, store.RenameUserHandleParams{NewHandle: "anita", ID: ana.ID}); err != nil {
		t.Fatal(err)
	}
	if err := s.Q.AddRenamedName(ctx, store.AddRenamedNameParams{Kind: "user", Slug: "ana", Subject: ana.ID, RenamedBy: &ana.ID}); err != nil {
		t.Fatal(err)
	}
	rows := findings(t, s, p)
	if len(rows) != 2 {
		t.Fatalf("hallazgos %+v", rows)
	}
	for _, r := range rows {
		if _, err := s.Mark(ctx, p, r.ID, claves.StateFalse, ana.ID); !errors.Is(err, claves.ErrOwn) {
			t.Errorf("la de %s, tras cambiar de nombre: %v", r.Agent, err)
		}
	}
	if _, err := s.Q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "otra"}); err == nil {
		t.Error("el nombre de antes no lo toma otra cuenta")
	}
}
