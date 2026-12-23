package releases_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/labels"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// TestVersionDeUnTroncoContraJigd: a una versión cortada en un tronco no la define el @N del que nació el tronco. No lleva lo que
// se revirtió allí antes del corte y sí lo que se le llevó después de nacer.
func TestVersionDeUnTroncoContraJigd(t *testing.T) {
	jd := jigdtest.Start(t)
	name := jd.NewProject(map[string]string{"README.md": "# app\n"})
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: name, Visibility: "public"})
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	c := jigd.New(jd.Socket)
	svc := releases.New(q, c, trunks.New(q, c), labels.New(q, conv.New(pool, q)), t.TempDir())
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "app"}
	who := trunks.Actor{Kind: "user", ID: &ana.ID, Name: "ana", ResponsibleID: &ana.ID}

	call := func(op string, args map[string]any) uint64 {
		t.Helper()
		args["project"], args["agent"] = name, "ana"
		var out struct {
			Tx uint64 `json:"tx"`
		}
		raw := jd.Call(op, args)
		if err := json.Unmarshal(raw, &out); err != nil || out.Tx == 0 {
			t.Fatalf("%s %v: %s %v", op, args, raw, err)
		}
		return out.Tx
	}
	graft := func(tx uint64, again bool) uint64 {
		return call("graft", map[string]any{"trunk": "v1", "source": fmt.Sprintf("principal@%d", tx), "motive": "lleva", "again": again})
	}
	revert := func(trunk string, tx uint64) uint64 {
		args := map[string]any{"tx": tx, "motive": "fuera"}
		if trunk != "" {
			args["trunk"] = trunk
		}
		return call("revert", args)
	}

	a := jd.Land(name, "", "arreglo A", map[string]string{"a.txt": "a\n"})
	if err := c.TrunkCreate(ctx, name, jigd.TrunkCreateInput{Name: "v1", Purpose: "versión uno", Origin: fmt.Sprintf("principal@%d", a), By: "ana"}); err != nil {
		t.Fatal(err)
	}
	b := jd.Land(name, "", "arreglo B", map[string]string{"b.txt": "b\n"})
	sinA := revert("", a)
	cc := jd.Land(name, "", "arreglo C", map[string]string{"c.txt": "c\n"})
	graft(b, false)
	graft(sinA, false)
	inB := uint64(2) // el @1 de v1 es su nacimiento
	inC := graft(cc, false)
	outC := revert("v1", inC)

	log, err := c.Log(ctx, name, 1, cc, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range log.Records {
		row := store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: int64(r.Tx), Parent: int64(r.Tx) - 1, Kind: r.IndexKind(), Agent: r.Agent,
			Motive: r.Motive, LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}
		if r.Kind.Of != nil {
			of := int64(*r.Kind.Of)
			row.OfTx = &of
		}
		if err := q.UpsertTrunkRecord(ctx, row); err != nil {
			t.Fatal(err)
		}
	}

	publish := func(in releases.Input) releases.Release {
		t.Helper()
		in.Publish = true
		rel, err := svc.Create(ctx, p, cp, who, cc, in)
		if err != nil {
			t.Fatalf("%s: %v", in.Tag, err)
		}
		return rel
	}
	listed := func(s releases.Summary) (in, undone []uint64) {
		for _, g := range s.Tasks {
			for _, it := range g.Items {
				in = append(in, it.Tx)
			}
		}
		for _, it := range s.Undone {
			undone = append(undone, it.Tx)
		}
		return in, undone
	}
	brings := func(what string, s releases.Summary, in, undone []uint64) {
		t.Helper()
		gotIn, gotUndone := listed(s)
		if fmt.Sprint(gotIn) != fmt.Sprint(in) || fmt.Sprint(gotUndone) != fmt.Sprint(undone) || s.Total != len(in) {
			t.Errorf("%s: trae %v y deshechos %v (%d), quería %v y %v", what, gotIn, gotUndone, s.Total, in, undone)
		}
	}

	publish(releases.Input{Tag: "v1.0.0", Tx: a, Prerelease: true})
	patch := publish(releases.Input{Tag: "v1.0.1", Trunk: "v1", Tx: outC})
	brings("v1.0.1", patch.Summary, []uint64{b}, []uint64{cc})
	next := publish(releases.Input{Tag: "v2.0.0", Tx: cc})
	sinceA, _, err := svc.Brings(ctx, p, cp, next, nil)
	if err != nil {
		t.Fatal(err)
	}
	brings("v2.0.0", sinceA, []uint64{b, cc}, nil)
	sincePatch, err := svc.SummaryBetween(ctx, p, cp, patch, next)
	if err != nil {
		t.Fatal(err)
	}
	brings("v2.0.0 desde v1.0.1", sincePatch, []uint64{cc}, nil)
	pending, err := svc.SummaryBetween(ctx, p, cp, patch, releases.Release{Trunk: trunks.Principal, Tx: math.MaxInt64})
	if err != nil {
		t.Fatal(err)
	}
	brings("lo pendiente desde v1.0.1", pending, []uint64{cc}, nil)

	inPrincipal := func(tx uint64) func(uint64) bool {
		return func(upTo uint64) bool { return tx != a || upTo < sinA }
	}
	contains := func(tx uint64, first, stable string) {
		t.Helper()
		got, err := svc.Containing(ctx, p, tx, nil, inPrincipal(tx))
		if err != nil || got.TrunkErr != nil {
			t.Fatal(err, got.TrunkErr)
		}
		var f, s string
		if got.First != nil {
			f = got.First.Tag
		}
		if got.Stable != nil {
			s = got.Stable.Tag
		}
		if f != first || s != stable {
			t.Errorf("@%d: primera %q y estable %q, quería %q y %q", tx, f, s, first, stable)
		}
	}
	contains(a, "v1.0.0", "") // v1 la tenía de nacimiento y se le llevó la reversión antes del corte
	contains(b, "v1.0.1", "v1.0.1")
	contains(cc, "v2.0.0", "v2.0.0") // revertido en v1 antes del corte

	// Llevado otra vez después del corte: v1.0.1 sigue sin él y la siguiente del tronco lo trae.
	again := graft(cc, true)
	contains(cc, "v2.0.0", "v2.0.0")
	v102 := publish(releases.Input{Tag: "v1.0.2", Trunk: "v1", Tx: again})
	brings("v1.0.2", v102.Summary, []uint64{cc}, nil)
	// Entre las del tronco (sin contar las de principal), la primera que lo lleva es v1.0.2.
	if got, err := svc.Containing(ctx, p, cc, nil, func(uint64) bool { return false }); err != nil || got.First == nil || got.First.Tag != "v1.0.2" {
		t.Errorf("@%d en el tronco: %+v %v", cc, got.First, err)
	}

	// Lo que una anterior llevaba y el tronco revierte después se dice en las notas.
	outB := revert("v1", inB)
	notes, err := svc.GenerateNotes(ctx, p, releases.NotesRequest{Trunk: "v1", Tx: outB, Tip: cc, Since: "v1.0.2"})
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("Se revirtió @%d en v1@%d", b, outB); notes.Changes != 0 || !strings.Contains(notes.Markdown, want) {
		t.Errorf("faltaba %q: %+v", want, notes)
	}
}
