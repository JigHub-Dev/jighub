package symbols_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/dbtest"
	"jighub/internal/index"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/symbols"
)

// Un árbol grande se lee con un listado por carpeta y los contenidos por tandas. Si jig está ocupado, el archivo no se
// marca como ilegible.
func TestIndexUpToReadsInBatches(t *testing.T) {
	ctx := context.Background()
	files := map[string]string{"bin.go": "package a\n\x00"}
	const dirs, each = 3, 40
	for d := range dirs {
		for f := range each {
			files[fmt.Sprintf("d%d/f%02d.go", d, f)] = fmt.Sprintf("package d\n\nfunc F%d_%d() {}\n", d, f)
		}
	}
	busy := false
	fj := fakejigd.New(t, fakejigd.Repo{Project: "jig", Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea", Task: "t", Files: files}},
		Answer: func(op string, _ map[string]any) (any, *jigd.Error, bool) {
			if busy && (op == "cat" || op == "tree") {
				return nil, &jigd.Error{Code: "Busy", Message: "al tope"}, true
			}
			return nil, nil, false
		}})
	q := store.New(dbtest.Pool(t))
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := index.Refresh(ctx, q, fj.Client, p); err != nil {
		t.Fatal(err)
	}
	if _, _, err := index.RefreshPaths(ctx, q, fj.Client, p, 100); err != nil {
		t.Fatal(err)
	}
	s := &symbols.Service{Q: q, JD: fj.Client}

	// jig ocupado: la lectura suelta falla y el archivo sigue pendiente
	busy = true
	if err := s.IndexFile(ctx, p, "d0/f00.go", 1, 10); err == nil {
		t.Fatal("IndexFile al tope: quería un error")
	}
	busy = false
	if left, err := s.MissingCount(ctx, p, 1); err != nil || left != len(files) {
		t.Fatalf("pendientes tras el tope: %d (%v), quería %d", left, err, len(files))
	}

	cats, trees, blobs := fj.Calls("cat"), fj.Calls("tree"), fj.Calls("trunk_blobs")
	done, left, err := s.IndexUpTo(ctx, p, 1, 1000, time.Minute)
	if err != nil || done != len(files) || left != 0 {
		t.Fatalf("indexados %d, quedan %d (%v)", done, left, err)
	}
	if got := fj.Calls("cat") - cats; got != 0 {
		t.Errorf("lecturas sueltas: %d", got)
	}
	// las tres carpetas y la raíz, y como mucho una tanda por vuelta
	if got := fj.Calls("tree") - trees; got != dirs+1 {
		t.Errorf("listados: %d, quería %d", got, dirs+1)
	}
	if got := fj.Calls("trunk_blobs") - blobs; got < 1 || got > 3 {
		t.Errorf("tandas: %d", got)
	}
	if c, err := s.CoverageAt(ctx, p, 1); err != nil || c.Skipped != 1 { // solo el binario
		t.Errorf("saltados %d (%v), quería 1", c.Skipped, err)
	}
}
