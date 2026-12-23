package parada_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/parada"
	"jighub/internal/store"
)

// El freno solo alcanza a agentes: con el proyecto parado o el agente parado no entran; las personas siguen.
func TestFreno(t *testing.T) {
	ctx := context.Background()
	q := store.New(dbtest.Pool(t))
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	bot, err := q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot-ana", DisplayName: "Bot", ResponsibleUserID: &ana.ID, CreatedBy: &ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "uno", Name: "Uno", JigdProject: "uno", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	freno := parada.Freno(q)
	vetoed := func(u store.User) string {
		t.Helper()
		v, err := freno(ctx, authz.ActorOf(u), p, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if v == nil {
			return ""
		}
		if v.DejaPropuestas {
			t.Fatal("parado tampoco firma troncos de propuestas")
		}
		return v.Motivo
	}
	if m := vetoed(bot); m != "" {
		t.Fatalf("sin parar: %q", m)
	}
	at := pgtype.Timestamptz{Time: time.Now(), Valid: true}
	if _, err := q.SetAgentHalt(ctx, store.SetAgentHaltParams{ID: bot.ID, At: at, ByUser: ana.ID, Reason: "en bucle"}); err != nil {
		t.Fatal(err)
	}
	if m := vetoed(bot); !strings.Contains(m, "en bucle") {
		t.Fatalf("agente parado: %q", m)
	}
	if _, err := q.ClearAgentHalt(ctx, bot.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := q.InsertProjectHalt(ctx, store.InsertProjectHaltParams{ProjectID: p.ID, ByUser: ana.ID, Reason: "congelado", At: at}); err != nil {
		t.Fatal(err)
	}
	if m := vetoed(bot); !strings.Contains(m, "congelado") {
		t.Fatalf("proyecto parado: %q", m)
	}
	if m := vetoed(ana); m != "" {
		t.Fatalf("una persona no se para: %q", m)
	}
	var stopped *parada.Stopped
	if err := parada.Check(ctx, q, p.ID, nil); !errors.As(err, &stopped) {
		t.Fatalf("proyecto parado sin cuenta: %v", err)
	}
}
