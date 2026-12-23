package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/autoria"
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

func TestActividadDeLoQueSigues(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t) // ana, dueña
	ana := mustUser(t, e, "ana")
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	robot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "robot", ResponsibleUserID: &ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE users SET agent_public = true WHERE id = $1`, robot.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/actividad"), 200, "Actividad", "Todavía no sigues a nadie")

	landAt(t, e, p, 10, "robot", "ana", "migrar", 3*time.Hour)
	landAt(t, e, p, 11, "robot", "ana", "migrar", 2*time.Hour)
	landAt(t, e, p, 12, "ana", "", "revisar", time.Hour)
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.FollowUser(ctx, store.FollowUserParams{FollowerID: ana.ID, FolloweeUserID: &robot.ID}); err != nil {
		t.Fatal(err)
	}

	// Agrupado por tarea: dos lands de «migrar» son un renglón; lo de ana (sin ser seguida) no sale.
	b := expect(t, e.get(t, "/actividad"), 200, "migrar", "2 lands", "robot")
	if strings.Contains(b, "revisar") {
		t.Errorf("solo sale lo de las cuentas que sigue: %.600s", b)
	}
	if strings.Count(b, `class="fila trabajo actividad-fila"`) != 1 {
		t.Errorf("un renglón por tarea: %.800s", b)
	}
	expect(t, e.get(t, "/actividad?fuente=observados"), 200, "Sin actividad que mostrar")
	// Observar el proyecto suma lo demás y marca la tarea como observada.
	expect(t, e.cpost(t, "/equipo/jig/observar", url.Values{"nivel": {"todo"}}), 303)
	expect(t, e.get(t, "/actividad?fuente=observados"), 200, "revisar", "migrar")
	b = expect(t, e.get(t, "/actividad"), 200, "Seguido y observado", "Observado")
	_ = b
	// Filtros por cuenta y por quién entró el land.
	b = expect(t, e.get(t, "/actividad?quien=robot"), 200, "migrar")
	if strings.Contains(b, "revisar") {
		t.Errorf("quien=robot deja solo lo del agente: %.600s", b)
	}
	b = expect(t, e.get(t, "/actividad?tipo=persona"), 200, "revisar")
	if strings.Contains(b, "migrar") {
		t.Errorf("tipo=persona deja solo lo que entró una persona: %.600s", b)
	}
	b = expect(t, e.get(t, "/actividad?quien=nadie&tipo=agente"), 200, "migrar") // una cuenta que no sigue se ignora
	_ = b

	// Quien no puede ver el proyecto no ve su actividad aunque siga al agente.
	e.sessionFor(t, beto.ID)
	if err := e.q.FollowUser(ctx, store.FollowUserParams{FollowerID: beto.ID, FolloweeUserID: &robot.ID}); err != nil {
		t.Fatal(err)
	}
	b = expect(t, e.get(t, "/actividad"), 200, "Sin actividad que mostrar")
	if strings.Contains(b, "migrar") {
		t.Errorf("el proyecto es privado para beto: %.600s", b)
	}
	// Con proyecto público sí.
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility='public' WHERE id=$1`, p.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/actividad"), 200, "migrar")
	// Sin sesión, a entrar.
	if w := (&env{h: e.h, q: e.q}).get(t, "/actividad"); w.Code != 303 {
		t.Errorf("Actividad pide sesión: %d", w.Code)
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
	if n, _ := e.q.CountOpenNotifications(ctx, ana.ID); n != 0 {
		t.Fatalf("el resumen semanal no engorda el contador de Para mirar: %d", n)
	}
	// Se ve en Para mirar, con su enlace a Actividad.
	expect(t, e.get(t, "/para-mirar"), 200, "Esta semana, de lo que sigues", "Ver en Actividad")
}

// El anuncio de una organización seguida sale en Actividad; una discusión corriente, no, y sin leer el proyecto tampoco.
func TestActividadDeAnunciosDeOrganizacion(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ana := e.cookie
	p := proyectoJig(t, e)
	e.sql(t, `UPDATE projects SET visibility = 'internal' WHERE id = $1`, p)
	for _, d := range [][2]string{{"anuncios", "Novedad de la casa"}, {"general", "Charla corriente"}} {
		if w := e.post(t, "/equipo/jig/discusiones", url.Values{"categoria": {d[0]}, "titulo": {d[1]}, "texto": {"Texto."}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("abrir: %d %s", w.Code, body(w))
		}
	}
	e.sql(t, `INSERT INTO org_discussions (org_id, project_id) SELECT org_id, id FROM projects WHERE id = $1`, p)
	luis := e.addUser(t, "luis", "reader", false)
	e.sql(t, `INSERT INTO follows (follower_id, followee_org_id) SELECT $1, org_id FROM projects WHERE id = $2`, luis.ID, p)
	e.sessionFor(t, luis.ID)
	b := expect(t, e.get(t, "/actividad"), http.StatusOK, "Novedad de la casa")
	if strings.Contains(b, "Charla corriente") {
		t.Error("una discusión corriente sale en Actividad")
	}
	e.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, p)
	e.sql(t, `DELETE FROM org_members WHERE user_id = $1`, luis.ID)
	if b := e.get(t, "/actividad").Body.String(); strings.Contains(b, "Novedad de la casa") {
		t.Error("sin leer el proyecto ve su anuncio")
	}
	e.cookie = ana
}
