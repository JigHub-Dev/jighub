package issues_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

func TestQueueIgnoresAnAssigneeWithoutAccess(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	bea, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "bea", DisplayName: "Bea"})
	if err != nil {
		t.Fatal(err)
	}
	e.queued(t, 1)
	if err := e.svc.Assign(ctx, e.cp, 1, conv.User(e.ana.ID, "ana"), "bea"); err != nil {
		t.Fatal(err)
	}
	reads := true
	e.svc.QueueAccess = func(_ context.Context, user, _ uuid.UUID) (bool, bool) {
		ok := user != bea.ID || reads
		return ok, ok
	}
	if got := e.take(t, "uno"); got != nil {
		t.Fatalf("se dio un issue asignado a quien sí tiene acceso: #%d", got.Issue.Number)
	}

	reads = false
	items, err := e.svc.Queue(ctx, e.cp)
	if err != nil || len(items) != 1 || items[0].Others != "" || !slices.Equal(items[0].NoAccess, []string{"bea"}) || items[0].Waiting() != "" {
		t.Fatalf("cola = %+v %v", items, err)
	}
	if got := e.take(t, "uno"); got == nil || got.Issue.Number != 1 {
		t.Fatalf("no se dio: %+v", got)
	}
	// La asignación de la persona sigue puesta.
	i, err := e.svc.Load(ctx, e.cp, 1)
	if err != nil || !slices.ContainsFunc(i.Assignees, func(a issues.Assignee) bool { return a.Name == "bea" }) {
		t.Fatalf("asignados = %+v %v", i.Assignees, err)
	}
}

func TestQueueIgnoresTheQuestionOfSomeoneWhoCannotWorkThere(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.queued(t, 1)
	if got := e.take(t, "uno"); got == nil {
		t.Fatal("no se dio")
	}
	if _, err := e.svc.Ask(ctx, e.cp, e.taker(t, "uno"), issues.AskInput{Text: "¿Cuál uso?", Issue: 1, Blocked: true}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Release(ctx, e.cp, 1, conv.User(e.ana.ID, "ana"), issues.Releaser{User: e.ana.ID, Agent: "uno", Tried: "nada"}, "falta un dato"); err != nil {
		t.Fatal(err)
	}
	works := true
	e.svc.QueueAccess = func(context.Context, uuid.UUID, uuid.UUID) (bool, bool) { return true, works }
	if got := e.take(t, "dos"); got != nil {
		t.Fatalf("se dio con la pregunta esperando: #%d", got.Issue.Number)
	}
	works = false
	if got := e.take(t, "dos"); got == nil || got.Issue.Number != 1 {
		t.Fatalf("no se dio: %+v", got)
	}
}

// Un agente sin acceso, desactivado o sin responsable no cuenta como quien puede tomar una tarea: sale «Sin agente» y se avisa.
func TestQueueUnmatchedIgnoresWhoCannotWorkThere(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	start := time.Now()
	now := start
	e.svc.Now = func() time.Time { return now }
	var told []string
	e.svc.OnQueueMove = func(_ context.Context, _ conv.Project, m issues.QueueMove) {
		if m.Kind == issues.MoveUnmatched {
			told = append(told, fmt.Sprintf("%d %s", m.Number, m.Reason))
		}
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	role := func(user uuid.UUID) {
		t.Helper()
		exec(`INSERT INTO org_members (org_id, user_id, role) VALUES ($1, $2, 'reader')`, e.cp.OrgID, user)
		if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: e.cp.OrgID, ProjectID: e.cp.ID, UserID: &user, Role: "contributor"}); err != nil {
			t.Fatal(err)
		}
	}
	role(e.ana.ID)
	role(e.bot.ID)
	e.queued(t, 1)
	robot := e.taker(t, "robot")
	robot.Actor.UserID = &e.bot.ID // pide con su propia cuenta
	robot, err := e.svc.Declared(ctx, robot)
	if err == nil {
		err = e.svc.QueueAsked(ctx, e.cp, robot)
	}
	if err != nil {
		t.Fatal(err)
	}
	now = start.Add(2 * time.Hour)
	access := issues.QueueAccessFrom(e.q, authz.New(e.q))
	e.svc.QueueAccess = access
	unmatched := func() bool {
		t.Helper()
		items, err := e.svc.Queue(ctx, e.cp)
		if err != nil || len(items) != 1 {
			t.Fatalf("cola = %+v %v", items, err)
		}
		only, err := issues.QueueUnmatched(ctx, e.q, e.svc.QueueAccess, e.cp.ID, now)
		if err != nil || (len(only) == 1) != (items[0].Unmatched != "") {
			t.Fatalf("la cola y «me toca revisar» no dicen lo mismo: %+v %v", only, err)
		}
		return len(only) == 1
	}
	if unmatched() {
		t.Fatal("con acceso puede tomarla")
	}

	exec(`UPDATE users SET disabled_at = now() WHERE id = $1`, e.ana.ID)
	if !unmatched() {
		t.Fatal("su responsable ya no está")
	}
	if err := e.svc.SweepQueue(ctx); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(told, []string{"1 none_can"}) {
		t.Fatalf("avisado: %v", told)
	}
	exec(`UPDATE users SET disabled_at = NULL WHERE id = $1`, e.ana.ID)

	exec(`DELETE FROM project_roles WHERE user_id = $1`, e.bot.ID)
	if !unmatched() {
		t.Fatal("perdió el acceso")
	}

	// La cuenta desactivada no depende de la comprobación de acceso.
	e.svc.QueueAccess = nil
	exec(`UPDATE users SET disabled_at = now() WHERE id = $1`, e.bot.ID)
	if !unmatched() {
		t.Fatal("cuenta desactivada")
	}
}

// Lo tomado por quien ya no puede trabajar en el proyecto no espera a caducar: al pedir otro lo recibe, sin gastar intento.
func TestQueueFreesWhatSomeoneWhoCannotWorkThereHeld(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.queued(t, 1)
	bot := e.taker(t, "robot")
	bot.Actor.UserID = &e.bot.ID // lo toma con su propia cuenta
	if got := e.takeWith(t, bot); got == nil {
		t.Fatal("no se dio")
	}
	works := true
	e.svc.QueueAccess = func(_ context.Context, user, _ uuid.UUID) (bool, bool) {
		ok := user != e.bot.ID || works
		return ok, ok
	}
	if got := e.take(t, "dos"); got != nil {
		t.Fatalf("se dio lo que tiene quien sí puede trabajar: #%d", got.Issue.Number)
	}
	works = false
	if got := e.take(t, "dos"); got == nil || got.Issue.Number != 1 {
		t.Fatalf("no se dio: %+v", got)
	}
	items, err := e.svc.Queue(ctx, e.cp)
	if err != nil || len(items) != 1 || items[0].Holder != "dos" || items[0].Tries != 0 {
		t.Fatalf("cola = %+v %v", items, err)
	}
}
