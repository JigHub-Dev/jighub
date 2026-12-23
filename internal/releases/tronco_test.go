package releases_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// lineJig es un jig con el tronco `v1`, nacido de principal@2: su @2 es principal@3 injertado y su @3 solo existe allí.
type lineJig struct{ fakeJig }

func lineRecord(tx uint64, motive string) jigd.Record {
	return jigd.Record{Tx: tx, Agent: "robot-v1", Motive: motive, Kind: jigd.Kind{Type: "land"},
		TimeUnixMs: time.Date(2026, 12, 2, 10, int(tx), 0, 0, time.UTC).UnixMilli()}
}

func (lineJig) Log(ctx context.Context, _ string, from, to uint64, _ int) (jigd.LogResult, error) {
	var out jigd.LogResult
	if jigd.TrunkOf(ctx) != "v1" {
		return out, nil
	}
	for _, r := range []jigd.Record{lineRecord(3, "solo en la versión"), lineRecord(2, "arreglo traído"), lineRecord(1, "nace v1")} {
		if r.Tx >= from && r.Tx <= to {
			out.Records = append(out.Records, r)
		}
	}
	return out, nil
}

func (lineJig) Show(ctx context.Context, _ string, tx uint64) (jigd.Show, error) {
	var out jigd.Show
	if jigd.TrunkOf(ctx) == "v1" && tx == 2 {
		out.ServerSaw.GraftedFrom = &jigd.GraftFrom{Trunk: "principal", From: 3, To: 3, Exact: true}
	}
	return out, nil
}

// lineMarks guarda los marcadores de cada tronco por separado, como jig.
type lineMarks struct {
	markJig
	byTrunk map[string][]jigd.MarkerInfo
}

func (*lineMarks) Trunks(context.Context, string) (jigd.TrunksResult, error) {
	return jigd.TrunksResult{Trunks: []jigd.TrunkInfo{
		{Name: "principal", State: "abierto", Tip: 4},
		{Name: "v1", State: "abierto", Tip: 3, Origin: &jigd.Origin{Trunk: "principal", Tx: 2}},
	}}, nil
}

func (m *lineMarks) Markers(ctx context.Context, _ string) (jigd.MarkersResult, error) {
	return jigd.MarkersResult{Markers: m.byTrunk[jigd.TrunkOf(ctx)]}, nil
}

func (m *lineMarks) MarkCreate(ctx context.Context, _, name, kind string, tx uint64, _, by string) error {
	t := jigd.TrunkOf(ctx)
	m.byTrunk[t] = append(m.byTrunk[t], jigd.MarkerInfo{Name: name, Kind: kind, Tx: tx, CreatedBy: by})
	return nil
}

func TestReleaseFromVersionTrunk(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "public"})
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	at := pgtype.Timestamptz{Time: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), Valid: true}
	for tx, motive := range []string{"importado", "entrada", "arreglo de la entrada", "función nueva"} {
		kind := "land"
		if tx == 0 {
			kind = "import"
		}
		if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: int64(tx + 1), Parent: int64(tx), Kind: kind,
			Agent: "robot-a", Motive: motive, Folder: "f", LandedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "app"}
	marks := &lineMarks{byTrunk: map[string][]jigd.MarkerInfo{}}
	svc := releases.New(q, lineJig{}, trunks.New(q, marks), nil, t.TempDir())
	who := trunks.Actor{Kind: "user", ID: &ana.ID, Name: "ana", ResponsibleID: &ana.ID}
	publish := func(in releases.Input) releases.Release {
		t.Helper()
		in.Publish = true
		rel, err := svc.Create(ctx, p, cp, who, 4, in)
		if err != nil {
			t.Fatalf("%s: %v", in.Tag, err)
		}
		return rel
	}
	latest := func(want string) {
		t.Helper()
		got, err := svc.Latest(ctx, p.ID)
		if err != nil || got == nil || got.Tag != want {
			t.Fatalf("la última: %+v %v, quería %s", got, err, want)
		}
	}

	publish(releases.Input{Tag: "v1.0.0", Tx: 2})
	publish(releases.Input{Tag: "v1.1.0", Tx: 4})

	// El borrador de notas cuenta lo injertado como su @N de principal y lo demás con su número en el tronco.
	draft, err := svc.GenerateNotes(ctx, p, releases.NotesRequest{Trunk: "v1", Tip: 4, Link: "https://x.example/equipo/app"})
	if err != nil {
		t.Fatal(err)
	}
	if draft.PrevTag != "v1.0.0" || draft.Trunk != "v1" || draft.Tx != 3 || draft.Changes != 2 {
		t.Fatalf("borrador: %+v", draft)
	}
	for _, want := range []string{"/cambio/3)", "[v1@3](https://x.example/equipo/app/comparar/v1@2..3)"} {
		if !strings.Contains(draft.Markdown, want) {
			t.Errorf("falta %q:\n%s", want, draft.Markdown)
		}
	}
	for _, no := range []string{"/cambio/4", "nace v1"} {
		if strings.Contains(draft.Markdown, no) {
			t.Errorf("sobra %q:\n%s", no, draft.Markdown)
		}
	}

	patch := publish(releases.Input{Tag: "v1.0.1", Trunk: "v1"})
	if patch.Trunk != "v1" || patch.Tx != 3 || patch.BaseTx != 2 || patch.PrevTag != "v1.0.0" || patch.Summary.Total != 2 {
		t.Fatalf("v1.0.1: %+v", patch)
	}
	var own, grafted bool
	for _, g := range patch.Summary.Tasks {
		for _, it := range g.Items {
			own = own || (it.Trunk == "v1" && it.Tx == 3)
			grafted = grafted || (it.Trunk == "" && it.Tx == 3)
		}
	}
	if !own || !grafted {
		t.Fatalf("resumen: %+v", patch.Summary)
	}
	if len(marks.byTrunk["v1"]) != 1 || marks.byTrunk["v1"][0].Tx != 3 || len(marks.byTrunk[""]) != 2 {
		t.Fatalf("marcadores: %+v", marks.byTrunk)
	}
	if _, err := svc.Create(ctx, p, cp, who, 4, releases.Input{Tag: "v1.0.2", Trunk: "v1", Tx: 9}); !releases.IsUserError(err) {
		t.Fatalf("un @N que el tronco no tiene: %v", err)
	}
	if _, err := svc.Create(ctx, p, cp, who, 4, releases.Input{Tag: "v1.0.2", Trunk: "nada"}); !releases.IsUserError(err) {
		t.Fatalf("un tronco que no existe: %v", err)
	}

	// Publicado después, el arreglo de la línea vieja no pasa a ser la última; a mano sí, y una mayor quita la marca.
	latest("v1.1.0")
	if _, err := svc.SetLatest(ctx, p, who, "v1.0.1", true); err != nil {
		t.Fatal(err)
	}
	latest("v1.0.1")
	publish(releases.Input{Tag: "v1.2.0", Tx: 4})
	latest("v1.2.0")

	// Los archivos salen del tronco de la versión.
	if err := svc.StartBuild(p, patch, at.Time); err != nil {
		t.Fatal(err)
	}
	svc.Wait()
	assets, _ := svc.Assets(ctx, patch.ID)
	if len(assets) != 2 || assets[0].State != "ready" || assets[1].State != "ready" {
		t.Fatalf("archivos: %+v", assets)
	}

	// Una versión de antes de esto (sin las columnas nuevas) es de principal.
	if _, err := pool.Exec(ctx, `INSERT INTO releases (project_id, tag, tx, title, state, created_by, published_at)
		VALUES ($1, 'v9.0.0', 3, 'vieja', 'published', 'ana', now() - interval '1 year')`, p.ID); err != nil {
		t.Fatal(err)
	}
	old, err := svc.Get(ctx, p.ID, "v9.0.0")
	if err != nil || !old.OnPrincipal() || old.Position() != 3 || old.Ref() != "@3" {
		t.Fatalf("versión antigua: %+v %v", old, err)
	}
	latest("v9.0.0")
}
