package web_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/autoria"
	"jighub/internal/dbtest"
	"jighub/internal/store"
)

// landAt es un cambio que pasó por jighub: queda en el índice y con la cuenta de quien lo escribió, si la hay.
func landAt(t *testing.T, e *env, p store.Project, tx int64, agent, human, task string, ago time.Duration) {
	t.Helper()
	h := human
	err := e.q.UpsertTrunkRecord(context.Background(), store.UpsertTrunkRecordParams{
		ProjectID: p.ID, Tx: tx, Parent: tx - 1, Kind: "land", Agent: agent, Human: &h, Motive: "cambio de " + task, Task: task, Folder: "f",
		LandedAt: pgtype.Timestamptz{Time: time.Now().Add(-ago), Valid: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{agent, human} {
		if u, err := e.q.GetUserByHandle(context.Background(), name); err == nil {
			if err := autoria.Registrar(context.Background(), e.q, p.ID, uint64(tx), u.ID, uuid.Nil); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
}

func TestResumenSemanalDeSeguidos(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	ana := mustUser(t, e, "ana")
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	robot, _ := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "robot", ResponsibleUserID: &ana.ID})
	if _, err := e.pool(t).Exec(ctx, `UPDATE users SET agent_public = true WHERE id = $1`, robot.ID); err != nil {
		t.Fatal(err)
	}
	beto, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	cleo, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "cleo", DisplayName: "Cleo"})
	for _, f := range []store.User{ana, beto} {
		if err := e.q.FollowUser(ctx, store.FollowUserParams{FollowerID: f.ID, FolloweeUserID: &robot.ID}); err != nil {
			t.Fatal(err)
		}
	}
	landAt(t, e, p, 10, "robot", "ana", "migrar", 3*time.Hour)
	landAt(t, e, p, 11, "robot", "ana", "migrar", 2*time.Hour)
	landAt(t, e, p, 12, "robot", "ana", "limpiar", time.Hour)

	now := time.Now()
	n, err := e.srv.FollowDigestsForTest(ctx, now)
	if err != nil || n != 1 { // ana ve el proyecto privado; beto no ve nada y solo queda anotado
		t.Fatalf("resumen: %d %v", n, err)
	}
	inbox, _ := e.q.ListInbox(ctx, store.ListInboxParams{UserID: ana.ID, MaxFilas: 50})
	if len(inbox) != 1 || inbox[0].Kind != "digest-seguidos" || !strings.Contains(inbox[0].Title, "3 lands en 2 tareas") ||
		!strings.Contains(inbox[0].Body, "«migrar» en equipo/jig: 2 lands") {
		t.Fatalf("el resumen de ana: %+v", inbox)
	}
	if bi, _ := e.q.ListInbox(ctx, store.ListInboxParams{UserID: beto.ID, MaxFilas: 50}); len(bi) != 0 {
		t.Fatalf("beto no ve el proyecto: no hay nada que contarle: %+v", bi)
	}
	if ci, _ := e.q.ListInbox(ctx, store.ListInboxParams{UserID: cleo.ID, MaxFilas: 50}); len(ci) != 0 {
		t.Fatal("quien no sigue a nadie no recibe resumen")
	}
	// Idempotente en la semana; la semana siguiente deja otro.
	if n, err := e.srv.FollowDigestsForTest(ctx, now.Add(time.Hour)); err != nil || n != 0 {
		t.Fatalf("la misma semana no repite: %d %v", n, err)
	}
	if inbox, _ = e.q.ListInbox(ctx, store.ListInboxParams{UserID: ana.ID, MaxFilas: 50}); len(inbox) != 1 {
		t.Fatalf("sigue siendo uno: %d", len(inbox))
	}
	if n, err := e.srv.FollowDigestsForTest(ctx, now.AddDate(0, 0, 7)); err != nil || n != 1 {
		t.Fatalf("la semana siguiente: %d %v", n, err)
	}
	// Estrellas y seguidores nuevos nunca avisan: tras seguir a ana y destacar el proyecto, ana no recibe nada nuevo.
	before, _ := e.q.ListInbox(ctx, store.ListInboxParams{UserID: ana.ID, MaxFilas: 50})
	if err := e.q.FollowUser(ctx, store.FollowUserParams{FollowerID: beto.ID, FolloweeUserID: &ana.ID}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.StarProject(ctx, store.StarProjectParams{UserID: beto.ID, ProjectID: p.ID}); err != nil {
		t.Fatal(err)
	}
	after, _ := e.q.ListInbox(ctx, store.ListInboxParams{UserID: ana.ID, MaxFilas: 50})
	if len(after) != len(before) {
		t.Fatalf("una estrella o un seguidor nuevo no avisan: %d -> %d", len(before), len(after))
	}
	if n := dbtest.Avisos(t, e.q, ana.ID); n != 0 {
		t.Fatalf("el resumen semanal no engorda el contador de Avisos: %d", n)
	}
	// Se ve en Avisos, y ahí está entero: el enlace del correo lleva a esa página.
	expect(t, e.get(t, "/avisos"), 200, "Esta semana, de lo que sigues", "«migrar» en equipo/jig")
	if inbox, _ = e.q.ListInbox(ctx, store.ListInboxParams{UserID: ana.ID, MaxFilas: 50}); len(inbox) == 0 || inbox[0].Href != "/avisos" {
		t.Fatalf("el resumen no enlaza a Avisos: %+v", inbox)
	}
}
