package atasco_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/atasco"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// jigFalso es un jig con un agente activo, un land esperando, el tronco en rojo y tres choques en a.go; `entered` es cuándo
// entró lo último.
type jigFalso struct {
	now      time.Time
	entered  time.Time
	incident bool
	noBoard  bool // el tablero no contesta y la última foto es vieja
}

func (j *jigFalso) ms(ago time.Duration) int64 { return j.now.Add(-ago).UnixMilli() }

func (j *jigFalso) Folders(context.Context, string) (jigd.Folders, error) {
	agent, photo := "bot", time.Minute
	if j.noBoard {
		photo = 3 * time.Hour
	}
	return jigd.Folders{Folders: []jigd.Folder{{Folder: "p-1", Agent: &agent, State: "busy", BusySinceMs: j.ms(5 * time.Hour), LastPhotoMs: j.ms(photo)}}}, nil
}

func (j *jigFalso) Board(context.Context, string) (jigd.Board, error) {
	if j.noBoard {
		return jigd.Board{}, errors.New("jig no contesta")
	}
	return jigd.Board{}, nil
}

func (j *jigFalso) Queue(context.Context, string) (jigd.Queue, error) {
	return jigd.Queue{Waiting: []jigd.QueueWaiting{{Agent: "bot", Folder: "p-1", SinceMs: (3 * time.Hour).Milliseconds()}}}, nil
}

func (j *jigFalso) records() jigd.LogResult {
	return jigd.LogResult{Records: []jigd.Record{{Tx: 9, Agent: "bot", Kind: jigd.Kind{Type: "land"}, TimeUnixMs: j.entered.UnixMilli()}}}
}

func (j *jigFalso) Log(context.Context, string, uint64, uint64, int) (jigd.LogResult, error) {
	return j.records(), nil
}

func (j *jigFalso) LogFiltered(context.Context, string, string, string, string, int) (jigd.LogResult, error) {
	return j.records(), nil
}

func (j *jigFalso) VerifyFull(context.Context, string) (jigd.VerifyFull, error) {
	var v jigd.VerifyFull
	if j.incident {
		v.Incident = &jigd.Incident{ID: 7, OpenedMs: j.ms(2 * time.Hour), Summary: "falla TestLogin"}
	}
	return v, nil
}

func (j *jigFalso) Events(context.Context, string, int64, int) (jigd.EventsResult, error) {
	return jigd.EventsResult{Cursor: 3}, nil
}

func (j *jigFalso) EventsAfter(_ context.Context, _ string, after int64, _ int) (jigd.EventsResult, error) {
	if after >= 3 {
		return jigd.EventsResult{Cursor: 3}, nil
	}
	var out []jigd.Event
	for i := range 3 {
		out = append(out, jigd.Event{Seq: int64(i + 1), Type: "conflict", Agent: "bot", TimeUnixMs: j.ms(time.Duration(30-i) * time.Minute), Paths: json.RawMessage(`["a.go"]`)})
	}
	return jigd.EventsResult{Events: out, Cursor: 3}, nil
}

func (j *jigFalso) Freezes(context.Context, string) ([]jigd.JigFreeze, error) { return nil, nil }

// Una vez por episodio, a quien administra y no a quien no tiene acceso, y se cierra sola cuando pasa.
func TestCheckOpensOnceAndClosesByItself(t *testing.T) {
	ctx := context.Background()
	q := store.New(dbtest.Pool(t))
	user := func(h string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	ana, fuera := user("ana"), user("fuera")
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	p, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "cerrado", Name: "Cerrado", JigdProject: "cerrado", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: 9, Parent: 8, Kind: "land", Agent: "bot", Motive: "cambio", Files: 1,
		LandedAt: pgtype.Timestamptz{Time: now.Add(-4 * time.Hour), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	jig := &jigFalso{now: now, entered: now.Add(-4 * time.Hour), incident: true}
	svc := &atasco.Service{Q: q, JD: jig, Hub: notify.New(q, notify.OrgDirectory{Q: q}, nil), Now: func() time.Time { return jig.now }}

	open := func() map[string]bool {
		rows, err := q.StallOpenAlerts(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, r := range rows {
			out[r.Kind] = true
		}
		return out
	}
	notices := func(u store.User) int64 {
		n, err := q.CountOpenNotifications(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	for pass := range 2 {
		if err := svc.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
		if got := open(); len(got) != 3 || !got[atasco.NoLand] || !got[atasco.Red] || !got[atasco.File] {
			t.Fatalf("pasada %d: abiertas %v", pass, got)
		}
		if a, f := notices(ana), notices(fuera); a != 3 || f != 0 {
			t.Fatalf("pasada %d: ana %d avisos (quería 3), quien no tiene acceso %d", pass, a, f)
		}
	}

	// Sin tablero no se sabe si sigue habiendo agentes: la alerta abierta no se cierra.
	jig.noBoard = true
	if err := svc.Check(ctx, p); err != nil {
		t.Fatal(err)
	}
	if got := open(); !got[atasco.NoLand] {
		t.Fatalf("sin tablero se cerró: %v", got)
	}
	jig.noBoard = false

	jig.now = now.Add(atasco.Every)
	jig.entered, jig.incident = jig.now, false
	if err := svc.Check(ctx, p); err != nil {
		t.Fatal(err)
	}
	if got := open(); len(got) != 0 {
		t.Fatalf("entró un cambio y volvió el verde: quedan %v", got)
	}
	if n := notices(ana); n != 0 {
		t.Errorf("los avisos se cierran con el episodio: quedan %d", n)
	}
}
