package labels_test

import (
	"context"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// convConIssues registra los issues, como el servidor: sin el tipo, conv no admite poner etiquetas en ellos.
func convConIssues(pool *pgxpool.Pool, q *store.Queries) *conv.Service {
	c := conv.New(pool, q)
	c.Register(conv.Kind{Name: "issue", Label: "issue", Path: func(k string) string { return "/issues/" + k }})
	return c
}

func TestGroup(t *testing.T) {
	for name, want := range map[string]string{
		"prioridad::alta": "prioridad", "Estado :: en curso": "Estado", "a::b::c": "a::b",
		"prioridad:alta": "", "bug": "", "::alta": "", "prioridad::": "", "prioridad:: ": "",
	} {
		if got := labels.Group(name); got != want {
			t.Errorf("Group(%q) = %q, quería %q", name, got, want)
		}
	}
	if !labels.SameGroup("P::alta", "p::baja") || labels.SameGroup("bug", "mejora") || labels.SameGroup("a::x", "a::b::c") {
		t.Fatal("SameGroup")
	}
}

func TestExclusiveGroupKeepsOne(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jighub", Name: "jighub", JigdProject: "jighub", Visibility: "private"})
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	ls := labels.New(q, convConIssues(pool, q))
	proj := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "jighub"}
	who := conv.User(ana.ID, "ana")
	mk := func(name string) labels.Label {
		l, err := ls.Create(ctx, proj, false, labels.Input{Name: name, Color: "2563eb"})
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	high, low, ui, loose := mk("prioridad::alta"), mk("Prioridad::baja"), mk("area::ui"), mk("prioridad:media")
	sub := conv.Subject{Project: proj, Kind: "issue", Key: "1"}
	on := func() []string {
		m, err := ls.ForSubjects(ctx, proj, "issue", []string{"1"})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, l := range m["1"] {
			out = append(out, l.Name)
		}
		slices.Sort(out)
		return out
	}
	for _, l := range []labels.Label{high, ui, loose} {
		if ok, err := ls.Apply(ctx, sub, l.ID, who); !ok || err != nil {
			t.Fatalf("poner %s: %v %v", l.Name, ok, err)
		}
	}
	// La del mismo grupo (sin mirar mayúsculas) sustituye; las demás, incluida la de un solo «:», se quedan.
	if ok, err := ls.Apply(ctx, sub, low.ID, who); !ok || err != nil {
		t.Fatalf("sustituir: %v %v", ok, err)
	}
	want := []string{"Prioridad::baja", "area::ui", "prioridad:media"}
	slices.Sort(want)
	if got := on(); !slices.Equal(got, want) {
		t.Fatalf("etiquetas = %v, quería %v", got, want)
	}
	if ok, err := ls.Apply(ctx, sub, low.ID, who); ok || err != nil {
		t.Fatalf("repetir no cambia nada: %v %v", ok, err)
	}
}

// conDos es un proyecto para las pruebas de «no se quita nada»: etiquetas puestas sin pasar por Apply, como las que ya estaban.
type conDos struct {
	ls    *labels.Service
	proj  conv.Project
	ana   store.User
	mk    func(name string) labels.Label
	put   func(l labels.Label, key string)
	names func(key string) []string
}

func nuevoConDos(t *testing.T) conDos {
	t.Helper()
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jighub", Name: "jighub", JigdProject: "jighub", Visibility: "private"})
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	ls := labels.New(q, convConIssues(pool, q))
	proj := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "jighub"}
	return conDos{ls: ls, proj: proj, ana: ana,
		mk: func(name string) labels.Label {
			l, err := ls.Create(ctx, proj, false, labels.Input{Name: name, Color: "2563eb"})
			if err != nil {
				t.Fatal(err)
			}
			return l
		},
		put: func(l labels.Label, key string) {
			if _, err := q.ApplyLabel(ctx, store.ApplyLabelParams{LabelID: l.ID, ProjectID: p.ID, SubjectKind: "issue", SubjectKey: key, AppliedBy: "ana"}); err != nil {
				t.Fatal(err)
			}
		},
		names: func(key string) []string {
			got, err := ls.ForSubjects(ctx, proj, "issue", []string{key})
			if err != nil {
				t.Fatal(err)
			}
			var out []string
			for _, l := range got[key] {
				out = append(out, l.Name)
			}
			slices.Sort(out)
			return out
		},
	}
}

// Renombrar a un grupo no quita nada: dice cuántos issues quedan con dos y con qué búsqueda verlos.
func TestRenameIntoGroupKeepsBoth(t *testing.T) {
	e, ctx := nuevoConDos(t), context.Background()
	high, low, other := e.mk("alta"), e.mk("prio::baja"), e.mk("ruido")
	e.put(low, "1")
	e.put(high, "1")
	e.put(other, "1")
	e.put(high, "2")
	got, err := e.ls.Update(ctx, e.proj, high.ID, labels.Input{Name: "prio::alta", Color: "2563eb"})
	if err != nil || !got.Regrouped {
		t.Fatalf("renombrar: %+v %v", got, err)
	}
	if n := e.names("1"); !slices.Equal(n, []string{"prio::alta", "prio::baja", "ruido"}) {
		t.Fatalf("al renombrar: %v", n)
	}
	d, err := e.ls.Doubled(ctx, e.proj, high.ID, true)
	if err != nil || d.Issues != 1 || d.Elsewhere != 0 || d.Partial || d.Query != "etiqueta:prio::alta etiqueta:prio::baja" {
		t.Fatalf("recuento: %+v %v", d, err)
	}
	if got, err = e.ls.Update(ctx, e.proj, high.ID, labels.Input{Name: "prio::alta", Color: "dc2626"}); err != nil || got.Regrouped {
		t.Fatalf("cambiar el color no la vuelve a meter: %+v %v", got, err)
	}
}

// Fusionar en una etiqueta de un grupo tampoco quita nada, y el plan ya dice cuántos quedarán con dos.
func TestMergeIntoGroupKeepsBoth(t *testing.T) {
	e, ctx := nuevoConDos(t), context.Background()
	high, low, old := e.mk("prio::alta"), e.mk("prio::baja"), e.mk("vieja")
	e.put(low, "2")
	e.put(old, "2")
	e.put(old, "3")
	plan, err := e.ls.PlanMerge(ctx, e.proj, old.ID, high.ID)
	if err != nil || plan.Doubles.Issues != 1 {
		t.Fatalf("plan: %+v %v", plan, err)
	}
	m, err := e.ls.Merge(ctx, e.proj, old.ID, high.ID, plan.Uses(), authz.ActorOf(e.ana), "")
	if err != nil || m.Doubles.Issues != 1 || m.Doubles.Query != "etiqueta:prio::alta etiqueta:prio::baja" {
		t.Fatalf("fusionar: %+v %v", m, err)
	}
	if n := e.names("2"); !slices.Equal(n, []string{"prio::alta", "prio::baja"}) {
		t.Fatalf("al fusionar: %v", n)
	}
}

// Al actualizar, las «a::b» que ya estaban puestas de dos en dos siguen así: no hay migración ni tarea que las toque. Solo
// cambian cuando alguien pone una del grupo en ese issue; repetir una regla sobre la que ya lleva no es ponerla.
func TestDoublesFromBeforeStay(t *testing.T) {
	e, ctx := nuevoConDos(t), context.Background()
	high, low, mid := e.mk("prio::alta"), e.mk("prio::baja"), e.mk("prio::media")
	for _, key := range []string{"1", "2"} {
		e.put(high, key)
		e.put(low, key)
	}
	both := []string{"prio::alta", "prio::baja"}
	who := conv.User(e.ana.ID, "ana")
	sub := conv.Subject{Project: e.proj, Kind: "issue", Key: "1"}
	if _, err := e.ls.Effective(ctx, e.proj); err != nil {
		t.Fatal(err)
	}
	if ok, err := e.ls.ApplyMissing(ctx, sub, high.ID, who); ok || err != nil {
		t.Fatalf("ApplyMissing de la que ya lleva: %v %v", ok, err)
	}
	if n := e.names("1"); !slices.Equal(n, both) {
		t.Fatalf("antes de poner: %v", n)
	}
	if ok, err := e.ls.Apply(ctx, sub, mid.ID, who); !ok || err != nil {
		t.Fatalf("poner: %v %v", ok, err)
	}
	if n := e.names("1"); !slices.Equal(n, []string{"prio::media"}) {
		t.Fatalf("al poner una del grupo: %v", n)
	}
	if n := e.names("2"); !slices.Equal(n, both) {
		t.Fatalf("el otro issue no se toca: %v", n)
	}
}
