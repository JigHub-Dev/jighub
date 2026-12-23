package issues_test

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// propose guarda una propuesta abierta como la deja proposals.Create: la autora es la cuenta que la sube.
func (e env) propose(t *testing.T, project uuid.UUID, number int, author store.User, title string, draft bool) {
	t.Helper()
	kind, resp, id := "user", author.ID, author.ID
	if author.ID == e.bot.ID {
		kind, resp = "agent", e.ana.ID
	}
	if _, err := e.q.InsertProposal(context.Background(), store.InsertProposalParams{
		ProjectID: project, Number: int32(number), Title: title, Trunk: "principal", BaseTx: 1,
		AuthorKind: kind, AuthorID: &id, AuthorName: author.Handle, AuthorDisplay: author.DisplayName, ResponsibleID: &resp, Draft: draft,
	}); err != nil {
		t.Fatal(err)
	}
}

// remark es un comentario publicado en la propuesta, con su fecha.
func (e env) remark(t *testing.T, number int, author store.User, at time.Time) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(),
		"INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_id, author_name, body, created_at) VALUES ($1, 'proposal', $2, 'user', $3, $4, 'visto', $5)",
		e.proj.ID, strconv.Itoa(number), author.ID, author.Handle, at); err != nil {
		t.Fatal(err)
	}
}

// entry es el issue en la cola tras la pasada de fondo.
func (e env) entry(t *testing.T, number int) issues.QueueItem {
	t.Helper()
	ctx := context.Background()
	if err := e.svc.SweepQueue(ctx); err != nil {
		t.Fatal(err)
	}
	items, err := e.svc.Queue(ctx, e.cp)
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range items {
		if i.Number == number {
			return i
		}
	}
	t.Fatalf("#%d no está en la cola", number)
	return issues.QueueItem{}
}

// claimed deja #1 tomado por «uno» con el token de ana y un reloj que se mueve a mano.
func claimed(t *testing.T) (env, *time.Time) {
	t.Helper()
	e := setup(t)
	now := time.Now()
	e.svc.Now = func() time.Time { return now }
	e.queued(t, 1)
	if e.take(t, "uno") == nil {
		t.Fatal("no tomó nada")
	}
	return e, &now
}

func TestQueueClaimWithOpenProposalDoesNotExpire(t *testing.T) {
	e, now := claimed(t)
	ctx := context.Background()
	e.propose(t, e.proj.ID, 100, e.ana, "Arregla el login, fixes #1", false)
	// Más plazos que el tope de intentos: sin la propuesta, habría caducado en el primero.
	for range issues.QueueMaxTries + 1 {
		*now = now.Add(issues.QueueLease + time.Minute)
		if i := e.entry(t, 1); i.Holder != "uno" || i.Tries != 0 || !i.ExpiresAt.After(*now) {
			t.Fatalf("con la propuesta abierta sigue siendo suyo: %+v", i)
		}
	}
	if out := e.take(t, "dos"); out != nil {
		t.Fatalf("se repartió dos veces: #%d", out.Issue.Number)
	}
	if _, err := e.svc.RenewTaken(ctx, e.cp, 1, e.taker(t, "uno")); err != nil {
		t.Fatalf("quien lo tiene puede renovar: %v", err)
	}
}

func TestQueueProposalInDescriptionAndClosedWithoutMerging(t *testing.T) {
	e, now := claimed(t)
	ctx := context.Background()
	e.propose(t, e.proj.ID, 100, e.ana, "Arregla el login", false)
	// El tipo lo registra el servicio de propuestas; aquí basta con que la conversación lo admita.
	e.conv.Register(conv.Kind{Name: "proposal", Label: "propuesta", Ref: func(k string) string { return "#" + k }, Path: func(k string) string { return "/propuestas/" + k }})
	if err := e.conv.SetDescription(ctx, conv.Subject{Project: e.cp, Kind: "proposal", Key: "100"}, conv.User(e.ana.ID, "ana"), "Fixes #1"); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(issues.QueueLease + time.Minute)
	if i := e.entry(t, 1); i.Holder != "uno" {
		t.Fatalf("el fixes de la descripción cuenta: %+v", i)
	}
	if _, err := e.pool.Exec(ctx, "UPDATE proposals SET state = 'closed', closed_at = $2 WHERE project_id = $1 AND number = 100", e.proj.ID, *now); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(issues.QueueLease + time.Minute)
	if i := e.entry(t, 1); i.Holder != "" || i.Tries != 1 {
		t.Fatalf("cerrada sin entrar, vuelve a la cola: %+v", i)
	}
	list, err := e.svc.Attempts(ctx, e.cp, 1)
	if err != nil || len(list) != 1 || !strings.Contains(list[0].Why, "#100 se cerró sin entrar") {
		t.Fatalf("intentos: %+v %v", list, err)
	}
	if out := e.take(t, "dos"); out == nil {
		t.Fatal("otro lo puede tomar")
	}
}

func TestQueueAbandonedProposalReleasesTheClaim(t *testing.T) {
	const day = 24 * time.Hour
	e, now := claimed(t)
	ctx := context.Background()
	start := *now
	leo, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "leo", DisplayName: "Leo"})
	if err != nil {
		t.Fatal(err)
	}
	e.propose(t, e.proj.ID, 100, e.ana, "fixes #1", false)
	// Lo que hace la propia cuenta no cuenta: ni comentar ni tocar la propuesta.
	e.remark(t, 100, e.ana, start.Add(29*day))
	if _, err := e.pool.Exec(ctx, "UPDATE proposals SET rev = rev + 1, updated_at = $2 WHERE project_id = $1 AND number = 100", e.proj.ID, start.Add(29*day)); err != nil {
		t.Fatal(err)
	}
	// Que otra persona la mire sí: el plazo vuelve a contar desde ahí.
	e.remark(t, 100, leo, start.Add(20*day))
	*now = start.Add(45 * day)
	if i := e.entry(t, 1); i.Holder != "uno" {
		t.Fatalf("otra persona la miró hace 25 días: %+v", i)
	}
	*now = start.Add(51 * day)
	if i := e.entry(t, 1); i.Holder != "" || i.Tries != 1 {
		t.Fatalf("parada 31 días, se libera: %+v", i)
	}
}

func TestQueueOwnCommentsDoNotKeepAProposalAlive(t *testing.T) {
	const day = 24 * time.Hour
	e, now := claimed(t)
	start := *now
	e.propose(t, e.proj.ID, 100, e.ana, "fixes #1", false)
	e.remark(t, 100, e.ana, start.Add(29*day))
	*now = start.Add(31 * day)
	if i := e.entry(t, 1); i.Holder != "" || i.Tries != 1 {
		t.Fatalf("su propio comentario no la mantiene viva: %+v", i)
	}
}

func TestQueueProposalsThatDoNotKeepTheClaim(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	now := time.Now()
	e.svc.Now = func() time.Time { return now }
	e.queued(t, 4)
	for _, name := range []string{"uno", "dos", "tres", "cuatro"} {
		if e.take(t, name) == nil {
			t.Fatal("no tomó nada")
		}
	}
	leo, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "leo", DisplayName: "Leo"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: e.cp.OrgID, Slug: "otro", Name: "otro", JigdProject: "otro", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	e.propose(t, e.proj.ID, 101, leo, "fixes #1", false)                // de otra persona
	e.propose(t, e.proj.ID, 102, e.ana, "fixes #2", true)               // borrador
	e.propose(t, e.proj.ID, 103, e.ana, "mira #3, fixes otro#3", false) // no pide cerrarlo
	e.propose(t, other.ID, 104, e.ana, "fixes #4", false)               // de otro proyecto
	now = now.Add(issues.QueueLease + time.Minute)
	for n := 1; n <= 4; n++ {
		if i := e.entry(t, n); i.Holder != "" || i.Tries != 1 {
			t.Fatalf("#%d debía caducar: %+v", n, i)
		}
	}
}

func TestQueueProposalOfTheHoldingAgentAccount(t *testing.T) {
	e := setup(t)
	now := time.Now()
	e.svc.Now = func() time.Time { return now }
	e.queued(t, 1)
	// Ana lo toma en nombre de su agente con cuenta y la propuesta la sube el agente con su token.
	if e.take(t, "robot") == nil {
		t.Fatal("no tomó nada")
	}
	e.propose(t, e.proj.ID, 100, e.bot, "fixes #1", false)
	now = now.Add(issues.QueueLease + time.Minute)
	if i := e.entry(t, 1); i.Holder != "robot" || i.Tries != 0 {
		t.Fatalf("la propuesta de su agente lo sostiene: %+v", i)
	}
}
