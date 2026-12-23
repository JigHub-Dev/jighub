package issues_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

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
