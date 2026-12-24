package atasco_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"jighub/internal/atasco"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// jigTronco da el tronco como jig (del más nuevo al más viejo, desde from) y apunta cuántos registros dio cada `log`.
type jigTronco struct {
	*jigFalso
	history []jigd.Record
	given   []int
}

func (j *jigTronco) Log(_ context.Context, _ string, from, _ uint64, limit int) (jigd.LogResult, error) {
	var out []jigd.Record
	for i := len(j.history) - 1; i >= 0 && len(out) < limit; i-- {
		if j.history[i].Tx >= from {
			out = append(out, j.history[i])
		}
	}
	j.given = append(j.given, len(out))
	return jigd.LogResult{Records: out}, nil
}

// Sin cambios no se vuelve a leer el tronco, y la alerta que solo depende del paso del tiempo sale igual.
func TestElTroncoNoSeReleeSinCambios(t *testing.T) {
	ctx := context.Background()
	q := store.New(dbtest.Pool(t))
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "uno", Name: "Uno", JigdProject: "uno", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	jig := &jigTronco{jigFalso: &jigFalso{now: start}}
	land := func(at time.Time) {
		jig.history = append(jig.history, jigd.Record{Tx: uint64(len(jig.history) + 1), Agent: "bot", Kind: jigd.Kind{Type: "land"}, TimeUnixMs: at.UnixMilli()})
	}
	for range 3 {
		land(start.Add(-time.Minute))
	}
	svc := &atasco.Service{Q: q, JD: jig, Hub: notify.New(q, notify.OrgDirectory{Q: q}, nil), Now: func() time.Time { return jig.now }}
	pass := func(stalled bool, given ...int) {
		t.Helper()
		jig.given = nil
		if err := svc.Check(ctx, p); err != nil {
			t.Fatal(err)
		}
		rows, err := q.StallOpenAlerts(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		open := slices.ContainsFunc(rows, func(a store.StallAlert) bool { return a.Kind == atasco.NoLand })
		if open != stalled || !slices.Equal(jig.given, given) {
			t.Fatalf("alerta %v, registros por `log` %v; quería %v y %v", open, jig.given, stalled, given)
		}
	}

	pass(false, 3)
	jig.now = start.Add(3 * time.Hour)
	pass(true, 1) // nada cambió: solo el último visto
	land(jig.now)
	pass(false, 2) // ese y el nuevo
}
