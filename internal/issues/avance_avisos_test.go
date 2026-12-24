package issues_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/claves"
	"jighub/internal/conv"
	"jighub/internal/issues"
)

// Declararse atascado avisa una vez por atasco, sin la línea del agente.
func TestStuckNoticeOncePerEpisode(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	episodes := 0
	e.svc.OnStuck = func(context.Context, conv.Project, uuid.UUID, string, time.Time) { episodes++ }
	asked := 0
	e.svc.StuckResponders = func(context.Context, conv.Project, uuid.UUID) ([]uuid.UUID, error) {
		if asked++; asked == 1 { // un fallo al saber a quién avisar se reintenta: el aviso no se pierde
			return nil, errors.New("base caída")
		}
		return []uuid.UUID{e.ana.ID}, nil
	}
	who := issues.Taker{Actor: conv.Actor{UserID: &e.ana.ID}, Agent: "uno"}
	for _, line := range []string{"secreto", "secreto"} {
		if _, err := e.svc.SayProgress(ctx, e.cp, who, line, true); err != nil {
			t.Fatal(err)
		}
	}
	var rows int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE user_id = $1 AND kind = 'agente-atascado'
		AND title NOT LIKE '%secreto%' AND body = ''`, e.ana.ID).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if episodes != 1 || rows != 1 || asked != 2 {
		t.Fatalf("episodios %d, avisos %d, preguntas por a quién %d", episodes, rows, asked)
	}
}

// La línea, las notas y las preguntas las ven los miembros: una clave pegada en ellas se tapa al guardar y al enseñar lo
// que ya estaba guardado.
func TestSwarmTextsHideSecrets(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	token := "gh" + "p_" + strings.Repeat("Ab3dE7hJ9k", 4)[:36]
	masked := func(what, got string) {
		t.Helper()
		if strings.Contains(got, token[4:20]) || !strings.Contains(got, claves.Mask) {
			t.Fatalf("%s sin tapar", what)
		}
	}
	got, err := e.svc.SayProgress(ctx, e.cp, issues.Taker{Actor: conv.Actor{UserID: &e.ana.ID}, Agent: "uno"}, "probando con "+token, false)
	if err != nil {
		t.Fatal(err)
	}
	masked("la línea guardada", got.Line)
	if _, err := e.pool.Exec(ctx, "UPDATE agent_progress SET line = $1", "antes: "+token); err != nil {
		t.Fatal(err)
	}
	live, err := e.svc.LiveProgress(ctx, e.cp.ID)
	if err != nil || len(live) != 1 {
		t.Fatal(live, err)
	}
	masked("la línea ya guardada", live[0].Line)

	x, err := e.svc.Ask(ctx, e.cp, e.taker(t, "uno"), issues.AskInput{Text: "¿sirve " + token + "?", IfNoAnswer: "uso " + token})
	if err != nil {
		t.Fatal(err)
	}
	masked("la pregunta", x.Text)
	masked("lo que hará", x.IfNoAnswer)
	if _, err := e.pool.Exec(ctx, "UPDATE agent_questions SET question = $1", "antes: "+token); err != nil {
		t.Fatal(err)
	}
	list, err := e.svc.Questions(ctx, e.cp, "")
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	masked("la pregunta ya guardada", list[0].Text)

	masked("el estado ya guardado", issues.SavedText("antes: "+token, "", ""))
	e.queued(t, 1)
	if _, err := e.pool.Exec(ctx, "UPDATE issue_queue SET release_reason = $1", "antes: "+token); err != nil {
		t.Fatal(err)
	}
	masked("por qué volvió a la cola", e.queueState(t, 1).Reason)
}
