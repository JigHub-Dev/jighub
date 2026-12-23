package proposals_test

import (
	"errors"
	"strings"
	"testing"

	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Un borrador que puso una persona no lo suelta un agente, tampoco repartiéndolo, y la negativa dice quién fue y qué hacer; el que
// puso un agente, sí, sea él u otro.
func TestUnAgenteNoMarcaListoElBorradorDeUnaPersona(t *testing.T) {
	ctx, svc, p, _, ana, carmen, pool := newEnv(t)
	q := store.New(pool)
	setRole(t, q, p, carmen, "maintainer")
	bot, err := q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "robot", ResponsibleUserID: &carmen.ID})
	if err != nil {
		t.Fatal(err)
	}
	setRole(t, q, p, bot, "contributor")
	otro, err := q.CreateAgent(ctx, store.CreateAgentParams{Handle: "codex", DisplayName: "codex", ResponsibleUserID: &carmen.ID})
	if err != nil {
		t.Fatal(err)
	}
	setRole(t, q, p, otro, "contributor")
	refused := func(number int, who string) {
		t.Helper()
		var e *proposals.Error
		if err := svc.MarkReady(ctx, p, bot, number); !errors.As(err, &e) || !e.Forbidden {
			t.Fatalf("un agente marcó lista la #%d: %v", number, err)
		}
		for _, want := range []string{"@" + who, "que esa persona, o alguien con permiso, la marque lista"} {
			if !strings.Contains(e.Msg, want) {
				t.Errorf("la negativa de la #%d no dice %q: %s", number, want, e.Msg)
			}
		}
		if pr, err := svc.Get(ctx, p, number); err != nil || !pr.Draft {
			t.Fatalf("#%d dejó de ser borrador: %+v %v", number, pr, err)
		}
	}

	in := threeFiles()
	in.Draft = true
	born, err := svc.Create(ctx, p, ana, in) // nace en borrador
	if err != nil {
		t.Fatal(err)
	}
	refused(born.Number, ana.Handle)
	res, err := svc.Split(ctx, p, bot, born.Number, proposals.SplitInput{Version: 1, Groups: groups("main.go")})
	if err != nil {
		t.Fatal(err)
	}
	refused(res.Into[0].Number, ana.Handle)
	if err := svc.MarkReady(ctx, p, ana, born.Number); err != nil {
		t.Fatalf("una persona: %v", err)
	}

	if err := svc.MarkDraft(ctx, p, bot, born.Number); err != nil {
		t.Fatal(err)
	}
	if err := svc.MarkReady(ctx, p, bot, born.Number); err != nil {
		t.Fatalf("el que puso el agente: %v", err)
	}
	if err := svc.MarkDraft(ctx, p, otro, born.Number); err != nil {
		t.Fatal(err)
	}
	if err := svc.MarkReady(ctx, p, bot, born.Number); err != nil {
		t.Fatalf("el que puso otro agente: %v", err)
	}
	if err := svc.MarkDraft(ctx, p, carmen, born.Number); err != nil { // una persona lo frena
		t.Fatal(err)
	}
	refused(born.Number, carmen.Handle)
	if err := svc.MarkReady(ctx, p, ana, born.Number); err != nil { // otra persona con permiso
		t.Fatalf("otra persona: %v", err)
	}

	mine := readme("del agente")
	mine.Draft = true
	own, err := svc.Create(ctx, p, bot, mine) // nace en borrador, puesto por el propio agente
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.MarkReady(ctx, p, bot, own.Number); err != nil {
		t.Fatalf("su propia propuesta: %v", err)
	}
}
