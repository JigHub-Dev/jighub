package symbols_test

import (
	"context"
	"slices"
	"testing"

	"jighub/internal/dbtest"
	"jighub/internal/store"
	"jighub/internal/symbols"
)

// La búsqueda por nombre pide primero los que empiezan por el texto (por el índice) y solo si no llenan la respuesta, los que lo
// llevan dentro: el orden y lo que se corta tienen que salir de la unión de las dos.
func TestSearchPrefixBeforeContains(t *testing.T) {
	ctx := context.Background()
	q := store.New(dbtest.Pool(t))
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	s := &symbols.Service{Q: q}
	src := "package a\n\nfunc Xid() {}\nfunc IDLargo() {}\nfunc ID() {}\nfunc IDb() {}\nfunc a_b() {}\nfunc axb() {}\n"
	if err := s.IndexContent(ctx, p, "a.go", 1, []byte(src)); err != nil {
		t.Fatal(err)
	}
	names := func(query symbols.Query) []string {
		t.Helper()
		defs, err := s.Search(ctx, p, 1, query)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, d := range defs {
			out = append(out, d.Name)
		}
		return out
	}
	for _, c := range []struct {
		q    symbols.Query
		want []string
	}{
		{symbols.Query{Text: "id", Contains: true}, []string{"ID", "IDb", "IDLargo", "Xid"}},
		{symbols.Query{Text: "id"}, []string{"ID", "IDb", "IDLargo"}},
		{symbols.Query{Text: "id", Contains: true, Limit: 2}, []string{"ID", "IDb"}},
		{symbols.Query{Text: "a_", Contains: true}, []string{"a_b"}}, // el _ es una letra, no un comodín
		{symbols.Query{Text: "zzz", Contains: true}, []string{}},
	} {
		if got := names(c.q); !slices.Equal(got, c.want) {
			t.Errorf("%+v: %v, quería %v", c.q, got, c.want)
		}
	}
}
