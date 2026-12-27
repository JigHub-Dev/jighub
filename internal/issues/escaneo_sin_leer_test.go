package issues_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Un cambio que jig no deja leer (sus notas, o de quién es) no detiene a los de detrás, y cierra lo suyo cuando jig lo da.
func TestUnreadableChangeDoesNotHoldTheScan(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	for _, title := range []string{"Uno", "Dos", "Tres", "Cuatro"} {
		if _, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	sync := func(tip uint64) {
		t.Helper()
		if err := e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasAMano, Tip: tip}); err != nil {
			t.Fatal(err)
		}
	}
	open := func(n int) bool {
		t.Helper()
		i, err := e.svc.Get(ctx, e.cp, n)
		if err != nil {
			t.Fatal(err)
		}
		return i.Open()
	}
	sync(0)
	broken := errors.New("jig no contesta")
	notesErr := broken
	e.svc.Notes = func(context.Context, string, uint64) (string, error) { return "fixes #1", notesErr }
	m := &motorFijo{shows: map[uint64]jigd.Show{3: {Record: jigd.Record{Agent: "ana"}}}, showErr: map[uint64]error{3: broken}}
	e.svc.Jig = m
	if err := e.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: e.proj.ID, Tx: 1, Kind: "land", Agent: "robot", Motive: "con notas",
		Task: "t", Folder: "f", HasNotes: true, LandedAt: pgtype.Timestamptz{Time: time.Now().Add(time.Second), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	e.land(t, 2, "land", "fixes #2", "", nil)
	mark, err := issues.Marcar(ctx, e.q, e.proj.ID, e.ana.ID, 9, []issues.Confirmado{{Project: e.proj.ID, Number: 3}}, issues.Entra{Agent: "ana"})
	if err != nil {
		t.Fatal(err)
	}
	e.land(t, 3, "land", "unir "+mark, "", nil)
	e.land(t, 4, "land", "fixes #4", "", nil)
	sync(4)
	if !open(1) || open(2) || !open(3) || open(4) {
		t.Fatalf("lo que no se deja leer no detiene lo demás: %v %v %v %v", open(1), open(2), open(3), open(4))
	}
	sync(4) // sigue fallando: ni se pierde ni se da por leído
	if !open(1) || !open(3) {
		t.Fatal("cerró sin haber leído el cambio")
	}
	notesErr = nil
	delete(m.showErr, 3)
	sync(4)
	if open(1) || open(3) {
		t.Fatalf("al leerse, cierra lo suyo: %v %v", open(1), open(3))
	}
}
