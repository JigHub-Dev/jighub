package notify_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/notify"
	"jighub/internal/store"
)

// cola guarda los trabajos en vez de meterlos en River.
type cola struct{ jobs []notify.Fanout }

func (c *cola) EnqueueFanout(_ context.Context, _ pgx.Tx, f notify.Fanout) error {
	c.jobs = append(c.jobs, f)
	return nil
}

func conCola(t *testing.T) (context.Context, store.Querier, store.Project, []store.User, *notify.Hub, *cola) {
	t.Helper()
	pool, ctx, q, _, p, users := setupPool(t)
	hub, c := notify.New(q, nil, nil), &cola{}
	hub.SetOutbox(pool, c)
	return ctx, q, p, users, hub, c
}

func filas(t *testing.T, ctx context.Context, q store.Querier, u store.User) []store.ListInboxRow {
	t.Helper()
	rows, err := q.ListInbox(ctx, store.ListInboxParams{UserID: u.ID, IncluirHechas: false, MaxFilas: 50})
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// El proceso muere después de guardar y antes de repartir: queda el trabajo, y repetirlo no duplica.
func TestRepartoSeHaceDespuesYNoDuplica(t *testing.T) {
	ctx, q, p, users, hub, c := conCola(t)
	ev := notify.Event{Project: p, Kind: notify.KindMention, Title: "Te mencionan", Key: "m:1", Targets: []uuid.UUID{users[1].ID}}
	for range 2 {
		if _, err := hub.Publish(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	if len(c.jobs) != 1 {
		t.Fatalf("el mismo evento se encola una vez: %+v", c.jobs)
	}
	if got := filas(t, ctx, q, users[1]); len(got) != 0 {
		t.Fatalf("sin correr el trabajo no hay avisos: %+v", got)
	}
	for range 2 {
		if err := hub.RunFanout(ctx, c.jobs[0]); err != nil {
			t.Fatal(err)
		}
	}
	if got := filas(t, ctx, q, users[1]); len(got) != 1 {
		t.Fatalf("repetir el trabajo deja un solo aviso: %+v", got)
	}
}

func TestLoCerradoAntesDeRepartirNoSeAbre(t *testing.T) {
	ctx, q, p, users, hub, c := conCola(t)
	if _, err := hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindApproval, Title: "Aprobar", Subject: "a1", Key: "ap:1"}); err != nil {
		t.Fatal(err)
	}
	hub.Resolve(ctx, p, notify.KindApproval, "a1")
	if err := hub.RunFanout(ctx, c.jobs[0]); err != nil {
		t.Fatal(err)
	}
	if got := filas(t, ctx, q, users[0]); len(got) != 0 {
		t.Fatalf("ya estaba decidido: %+v", got)
	}
}

func TestSeguridadVaMarcada(t *testing.T) {
	ctx, _, p, users, hub, c := conCola(t)
	if _, err := hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindSecurity, Title: "Clave nueva", Key: "s:1", Targets: []uuid.UUID{users[1].ID}}); err != nil {
		t.Fatal(err)
	}
	if len(c.jobs) != 1 || !c.jobs[0].Security {
		t.Fatalf("la seguridad va a su cola: %+v", c.jobs)
	}
}

// El reparo dejado desde jighub ya está en la conversación: el del vigilante no abre otra fila.
func TestUnReparoUnaSolaFila(t *testing.T) {
	ctx, q, p, users, hub, c := conCola(t)
	ana := users[1]
	if err := q.InsertNotice(ctx, store.InsertNoticeParams{RecipientUserID: &ana.ID, ProjectID: p.ID, Kind: "review", SubjectKind: "land", SubjectKey: "3", FromName: "bea"}); err != nil {
		t.Fatal(err)
	}
	for i, by := range []string{"bea", "carmen"} {
		if _, err := hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindConcern, Tx: 3, Actor: "ana", Subject: "@3", Title: "Reparo", Key: "r:" + by,
			Data: map[string]any{"by": by}}); err != nil {
			t.Fatal(err)
		}
		if err := hub.RunFanout(ctx, c.jobs[i]); err != nil {
			t.Fatal(err)
		}
	}
	if got := filas(t, ctx, q, ana); len(got) != 1 {
		t.Fatalf("solo el reparo que no estaba en la conversación abre fila: %+v", got)
	}
}

// Sin nombre de jig vinculado, como cualquier cuenta recién hecha.
func TestElReparoPropioNoAvisa(t *testing.T) {
	ctx, q, p, _, hub, c := conCola(t)
	dora, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "dora", DisplayName: "Dora"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: p.OrgID, UserID: dora.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	for i, by := range []string{"dora", "otra"} {
		if _, err := hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindConcern, Tx: 3, Actor: "bot", Subject: "@" + by, Title: "Reparo de " + by, Key: "r:" + by,
			Data: map[string]any{"by": by}}); err != nil {
			t.Fatal(err)
		}
		if err := hub.RunFanout(ctx, c.jobs[i]); err != nil {
			t.Fatal(err)
		}
	}
	if got := filas(t, ctx, q, dora); len(got) != 1 || got[0].Title != "Reparo de otra" {
		t.Fatalf("su propio reparo no le avisa; el de otra persona sí: %+v", got)
	}
}
