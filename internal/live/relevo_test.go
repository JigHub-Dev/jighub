package live_test

import (
	"context"
	"testing"

	"jighub/internal/dbtest"
	"jighub/internal/live"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// Durante una actualización hay dos vigilantes: solo el líder escribe avisos; el otro repite en su Bus los que aparecen, y al tomar
// el relevo no duplica nada.
func TestDosVigilantes(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	f := &fake{}
	f.set(map[string]any{"id": 2, "summary": "pánico", "suspects": []int{2}}, "A3")
	jd := serve(t, f)
	bus := live.NewBus()
	ch, cancel := bus.Subscribe(p.ID)
	defer cancel()
	lider := false
	suplente := &live.Watcher{Q: q, JD: jd, Hub: notify.New(q, nil, nil), Bus: bus, OrgSlug: "equipo", Lider: func() bool { return lider }}
	paso := func(w *live.Watcher) {
		t.Helper()
		if err := w.Step(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	eventos := func() int64 {
		n, err := q.MaxEventID(ctx, &p.ID)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	paso(suplente)
	if eventos() != 0 {
		t.Fatal("el suplente no escribe avisos")
	}
	vaciar(ch)
	paso(&live.Watcher{Q: q, JD: jd, Hub: notify.New(q, nil, nil), OrgSlug: "equipo"}) // el líder, en otro proceso
	escritos := eventos()
	if escritos == 0 {
		t.Fatal("el líder publica")
	}
	paso(suplente)
	select {
	case s := <-ch:
		if s.Cursor != escritos {
			t.Fatalf("señal %+v, cursor esperado %d", s, escritos)
		}
	default:
		t.Fatal("el suplente debe repetir los avisos nuevos en su Bus")
	}
	lider = true
	paso(suplente)
	if eventos() != escritos {
		t.Fatal("tomar el relevo no duplica avisos")
	}
}

func vaciar(ch <-chan live.Signal) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}
