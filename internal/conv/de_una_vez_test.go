package conv_test

import (
	"context"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// refsEnv son los proyectos con issues, propuestas y cambios, y un servicio que apunta lo que le pide a la base.
type refsEnv struct {
	env
	counted *conv.Service
	asked   *dbtest.Consultas
}

func setupRefs(t *testing.T) refsEnv {
	t.Helper()
	e := setup(t)
	ctx := context.Background()
	pool, asked := dbtest.Contado(t, e.pool)
	q := store.New(pool)
	svc := conv.New(pool, q)
	issues.New(pool, q, svc, labels.New(q, svc))
	svc.Register(proposals.New(pool, q, nil, svc, nil).Kind())
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	acuario, err := e.q.ProjectBySlug(ctx, store.ProjectBySlugParams{OrgID: e.proj.OrgID, Slug: "acuario"})
	check(err)
	org, err := e.q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "otra", Name: "Otra"})
	check(err)
	far, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "lejos", Name: "lejos", JigdProject: "lejos", Visibility: "public"})
	check(err)
	for _, p := range []struct {
		id     uuid.UUID
		prefix string
	}{{e.proj.ID, "Issue"}, {acuario.ID, "Pez"}, {far.ID, "Lejano"}} {
		for n := int32(1); n <= 30; n++ {
			_, err := e.q.InsertIssue(ctx, store.InsertIssueParams{ProjectID: p.id, Number: n, Title: p.prefix + " " + strconv.Itoa(int(n)), Kind: "issue",
				AuthorKind: "user", AuthorID: &e.ana.ID, AuthorName: "ana"})
			check(err)
		}
		for n := int32(31); n <= 35; n++ {
			_, err := e.q.InsertProposal(ctx, store.InsertProposalParams{ProjectID: p.id, Number: n, Title: p.prefix + " propuesta " + strconv.Itoa(int(n)),
				Trunk: "principal", BaseTx: 1, AuthorKind: "user", AuthorID: &e.ana.ID, AuthorName: "ana", AuthorDisplay: "Ana", ResponsibleID: &e.ana.ID})
			check(err)
		}
	}
	return refsEnv{env: e, counted: svc, asked: asked}
}

// unaPorUna deja los tipos sin Found: cada referencia se pregunta por separado.
func unaPorUna(t *testing.T, svc *conv.Service) {
	t.Helper()
	for _, name := range []string{"land", "issue", "proposal"} {
		k, ok := svc.KindOf(name)
		if !ok || k.Found == nil {
			t.Fatalf("%s sin Found", name)
		}
		k.Found = nil
		svc.Register(k)
	}
}

type resolved struct {
	href, title string
	ok          bool
}

func look(r *conv.Resolver) map[string]resolved {
	out := map[string]resolved{}
	for _, p := range []string{"", "jighub", "acuario", "otra/lejos", "nadie"} {
		for n := uint64(1); n <= 100; n++ {
			if h, title, ok := r.Item(p, n); ok {
				out[p+"#"+strconv.FormatUint(n, 10)] = resolved{h, title, ok}
			}
			if h, title, ok := r.Land(p, n); ok {
				out[p+"@"+strconv.FormatUint(n, 10)] = resolved{h, title, ok}
			}
		}
	}
	return out
}

// Las consultas no crecen con las referencias: una por proyecto y tipo.
func TestReferenciasDeUnaVez(t *testing.T) {
	e := setupRefs(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	few := "#1 #31 #99 @1 jighub#2 acuario#1 acuario#31 acuario@1 otra/lejos#1 otra/lejos#31 otra/lejos@1"
	var b strings.Builder
	b.WriteString(few)
	for n := 2; n <= 40; n++ {
		b.WriteString(" #" + strconv.Itoa(n))
	}
	for n := 2; n <= 15; n++ {
		b.WriteString(" acuario#" + strconv.Itoa(n) + " otra/lejos#" + strconv.Itoa(n))
	}
	b.WriteString(" @2 @3 @4 @99 acuario@2 acuario@3")
	many := b.String()

	count := func(text string) (int, map[string]resolved) {
		e.asked.Tomar("")
		r := e.counted.NewResolver(ctx, e.proj, text)
		return len(e.asked.Tomar("")), look(r)
	}
	nFew, _ := count(few)
	nMany, got := count(many)
	if nFew != nMany {
		t.Fatalf("las consultas crecen con las referencias: %d y %d", nFew, nMany)
	}
	for at, want := range map[string]resolved{
		"#1":            {"/equipo/jighub/issues/1", "Issue 1", true},
		"#31":           {"/equipo/jighub/propuestas/31", "Issue propuesta 31", true},
		"jighub#2":      {"/equipo/jighub/issues/2", "Issue 2", true},
		"@2":            {"/equipo/jighub/cambio/2", "motivo", true},
		"acuario#1":     {"/equipo/acuario/issues/1", "Pez 1", true},
		"acuario#31":    {"/equipo/acuario/propuestas/31", "Pez propuesta 31", true},
		"acuario@3":     {"/equipo/acuario/cambio/3", "motivo", true},
		"otra/lejos#1":  {"/otra/lejos/issues/1", "Lejano 1", true},
		"otra/lejos#31": {"/otra/lejos/propuestas/31", "Lejano propuesta 31", true},
	} {
		if got[at] != want {
			t.Errorf("%s = %+v, se esperaba %+v", at, got[at], want)
		}
	}
	for _, at := range []string{"#99", "#36", "@99"} {
		if x, ok := got[at]; ok {
			t.Errorf("%s no existe y se enlaza: %+v", at, x)
		}
	}
	// Sin poder leer el otro proyecto, texto plano.
	blind := look(e.counted.NewResolver(context.Background(), e.proj, many))
	for at := range blind {
		if strings.HasPrefix(at, "acuario") || strings.HasPrefix(at, "otra/") {
			t.Errorf("sin permiso se enlaza %s", at)
		}
	}
	if !blind["#1"].ok {
		t.Error("lo propio se sigue enlazando")
	}
	// Lo mismo que preguntando de una en una.
	unaPorUna(t, e.counted)
	old, oldGot := count(many)
	if !reflect.DeepEqual(got, oldGot) {
		t.Errorf("de una vez y de una en una no coinciden:\n%+v\n%+v", got, oldGot)
	}
	t.Logf("%d referencias enlazadas: %d consultas (de una en una: %d)", len(got), nMany, old)
}

// Los enlaces propios y las citas entrantes piden los títulos de una vez.
func TestEnlacesYCitasDeUnaVez(t *testing.T) {
	e := setupRefs(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	ana := conv.User(e.ana.ID, "ana")
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "1"}
	n := 0
	grow := func(to int) {
		t.Helper()
		for n < to {
			n++
			k := strconv.Itoa(n)
			if err := e.counted.AddLink(ctx, sub, ana, "relates", "#"+k); err != nil {
				t.Fatal(err)
			}
			from := conv.Subject{Project: e.proj, Kind: "issue", Key: k}
			if _, err := e.counted.AddComment(ctx, from, ana, conv.CommentInput{Body: "mira @1"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	count := func() (links, cited int, l []conv.Link, c []conv.Backlink) {
		t.Helper()
		e.asked.Tomar("")
		l, err := e.counted.Links(ctx, sub)
		if err != nil {
			t.Fatal(err)
		}
		links = len(e.asked.Tomar(""))
		c, err = e.counted.CitedBy(ctx, sub)
		if err != nil {
			t.Fatal(err)
		}
		return links, len(e.asked.Tomar("")), l, c
	}
	grow(2)
	links, cited, _, _ := count()
	grow(20)
	links2, cited2, l, c := count()
	if links != links2 || cited != cited2 {
		t.Fatalf("las consultas crecen: enlaces %d y %d, citas %d y %d", links, links2, cited, cited2)
	}
	if len(l) != 20 || len(c) != 20 || l[0].Title != "Issue 1" || c[0].Title != "Issue 1" || c[19].Title != "Issue 20" {
		t.Fatalf("enlaces %+v\ncitas %+v", l, c)
	}
	unaPorUna(t, e.counted)
	oldLinks, oldCited, ol, oc := count()
	if !reflect.DeepEqual(l, ol) || !reflect.DeepEqual(c, oc) {
		t.Error("de una vez y de una en una no coinciden")
	}
	t.Logf("20 enlaces: %d consultas (antes %d); 20 citas: %d (antes %d)", links2, oldLinks, cited2, oldCited)
}
