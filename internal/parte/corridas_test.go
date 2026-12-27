package parte

import (
	"context"
	"testing"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/jigd"
)

func TestCorridasYDesplieguesEnUnaFrase(t *testing.T) {
	if got := (Runs{}).VerifySentence(idioma.Con(context.Background(), "es")); got != "" {
		t.Errorf("sin corridas: %q", got)
	}
	for r, want := range map[Runs]string{
		{Count: 1, Took: 40 * time.Second}:            "1 corrida de verificación, 40 s en total",
		{Count: 3, Failed: 1, Took: 12 * time.Minute}: "3 corridas de verificación, 1 en rojo, 12 min en total",
	} {
		if got := r.VerifySentence(idioma.Con(context.Background(), "es")); got != want {
			t.Errorf("%+v: %q", r, got)
		}
	}
	if got := (Runs{Count: 2, Failed: 2, Took: 2 * time.Hour}).TaskSentence(idioma.Con(context.Background(), "es")); got != "2 ejecuciones de tareas, 2 fallidas, 2 h en total" {
		t.Errorf("tareas: %q", got)
	}
	d := Deploy{Tx: 12, Environment: "prod", State: "en_curso", Rollback: true, By: "bot", DecidedBy: "ana"}
	if got := d.Sentence(idioma.Con(context.Background(), "es")); got != "vuelta a @12 en prod: en curso, lo pidió bot, lo decidió ana" {
		t.Errorf("despliegue: %q", got)
	}
}

func TestElRojoDeUnAgenteSoloEsElSuyo(t *testing.T) {
	now := time.Now()
	v := jigd.VerifyFull{Incident: &jigd.Incident{ID: 7, OpenedMs: now.Add(-time.Hour).UnixMilli(), Summary: "falla TestLogin",
		Responsible: &jigd.Responsible{Agent: "bot/sub"}}}
	for only, want := range map[string]int{"": 1, "bot": 1, "otro": 0} {
		g := &one{ctx: context.Background(), per: Period{Since: now.Add(-24 * time.Hour), Until: now}, only: only, reverts: map[uint64][]string{}}
		g.red(v)
		if len(g.out.Red) != want {
			t.Errorf("%q: %d", only, len(g.out.Red))
		}
	}
}
