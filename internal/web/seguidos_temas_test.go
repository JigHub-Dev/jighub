package web_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"jighub/internal/store"
)

// Quien solo sigue un tema también recibe el resumen semanal, con los proyectos públicos nuevos de ese tema.
func TestResumenSemanalDeTemas(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p := proyectoJig(t, e)
	e.sql(t, `UPDATE projects SET visibility = 'public', listed = true, topics = ARRAY['agentes'] WHERE id = $1`, p)
	cleo, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "cleo", DisplayName: "Cleo"})
	if err != nil {
		t.Fatal(err)
	}
	e.sql(t, `INSERT INTO topic_follows (user_id, topic) VALUES ($1, 'agentes')`, cleo.ID)

	if n, err := e.srv.FollowDigestsForTest(ctx, time.Now()); err != nil || n != 1 {
		t.Fatalf("resumen: %d %v", n, err)
	}
	inbox, _ := e.q.ListInbox(ctx, store.ListInboxParams{UserID: cleo.ID, MaxFilas: 50})
	if len(inbox) != 1 || inbox[0].Kind != "digest-seguidos" || !strings.Contains(inbox[0].Title, "1 proyecto nuevo") ||
		!strings.Contains(inbox[0].Body, "Proyecto nuevo del tema agentes: equipo/jig") {
		t.Fatalf("el resumen de cleo: %+v", inbox)
	}
}
