package index_test

import (
	"context"
	"slices"
	"testing"

	"jighub/internal/dbtest"
	"jighub/internal/store"
)

// path_current la mantiene un disparador: gana el @N más nuevo, así que rehacer uno anterior no resucita un borrado.
func TestPathCurrentFollowsTheNewestTouch(t *testing.T) {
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
	touch := func(tx int64, touches string) {
		t.Helper()
		if err := q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: p.ID, Tx: tx, Touches: []byte(touches)}); err != nil {
			t.Fatal(err)
		}
	}
	live := func(tx int64) []string {
		t.Helper()
		paths, err := q.PathsMatching(ctx, store.PathsMatchingParams{ProjectID: p.ID, Tx: tx, Patterns: []string{}, Lim: 10})
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(paths)
		return paths
	}
	const first = `[{"path":"A.go","op":"add","size":1},{"path":"dir/Ab.go","op":"add","size":1}]`
	touch(1, first)
	touch(2, `[{"path":"A.go","op":"delete","size":0}]`)
	if err := q.DeletePathTouchesAt(ctx, store.DeletePathTouchesAtParams{ProjectID: p.ID, Tx: 1}); err != nil {
		t.Fatal(err)
	}
	touch(1, first)
	if got, want := live(2), []string{"dir/Ab.go"}; !slices.Equal(got, want) {
		t.Fatalf("vigentes: %v, quería %v", got, want)
	}
	touch(3, `[{"path":"A.go","op":"add","size":2},{"path":"nuevo.go","op":"add","size":1}]`)
	// Los lenguajes y la licencia leen de aquí el tamaño de la última versión de cada archivo vigente.
	files, err := q.FacetFiles(ctx, p.ID)
	if err != nil || len(files) != 3 || files[0].Path != "A.go" || files[0].Size != 2 {
		t.Fatalf("vigentes con tamaño: %+v %v", files, err)
	}
	// Con jig de vuelta en un @N anterior, lo que nació después no sale y lo que ya existía, sí.
	if got, want := live(1), []string{"A.go", "dir/Ab.go"}; !slices.Equal(got, want) {
		t.Fatalf("en @1: %v, quería %v", got, want)
	}
	byName, err := q.PathsByNamePrefix(ctx, store.PathsByNamePrefixParams{ProjectID: p.ID, Tx: 3, Low: "a", High: "a\U0010FFFF", Lim: 10})
	if want := []string{"A.go", "dir/Ab.go"}; err != nil || !slices.Equal(byName, want) {
		t.Fatalf("por nombre: %v %v, quería %v", byName, err, want)
	}
}
