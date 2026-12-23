package proposals_test

import (
	"strings"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

func TestReviewedSince(t *testing.T) {
	for name, c := range map[string]struct {
		r     proposals.Reviewed
		seen  int
		k     int
		sight bool
	}{
		"nada":                          {r: proposals.Reviewed{Current: 3}},
		"comentó una anterior":          {r: proposals.Reviewed{Line: 1, Current: 3}, seen: 2, k: 1},
		"comentó la actual":             {r: proposals.Reviewed{Line: 3, Current: 3}, seen: 1},
		"solo vio una anterior":         {r: proposals.Reviewed{Current: 3}, seen: 2, k: 2, sight: true},
		"vio la actual":                 {r: proposals.Reviewed{Current: 3}, seen: 3},
		"la actual la subió ella":       {r: proposals.Reviewed{Line: 1, Current: 3, Own: true}, seen: 1},
		"vio una posterior a la actual": {r: proposals.Reviewed{Current: 2}, seen: 5},
	} {
		if k, sight := c.r.Since(c.seen); k != c.k || sight != c.sight {
			t.Errorf("%s: %d %v, quería %d %v", name, k, sight, c.k, c.sight)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, ana, "maintainer") // varias versiones seguidas sin topar los cupos de fuera
	cs := conv.New(pool, store.New(pool))
	cs.Register(svc.Kind())
	files := func(readme string, extra ...proposals.FileInput) proposals.Input {
		return proposals.Input{Title: "Guía", Files: append([]proposals.FileInput{{Path: "README.md", Content: []byte("# app\n" + readme + "\n")}}, extra...)}
	}
	nuevo := proposals.FileInput{Path: "nuevo.txt", Content: []byte("hola\n")}
	pr, err := svc.Create(ctx, p, ana, files("uno"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cs.AddComment(ctx, proposals.Subject(svc.Project(ctx, p), pr.Number), conv.User(carmen.ID, carmen.Handle), conv.CommentInput{
		Body: "¿uno?", Anchor: &conv.Anchor{Tx: 1, Path: "README.md", Side: "new", Line: 2, Ctx: []conv.CtxLine{{Op: "+", New: 2, Text: "uno", Sel: true}}},
	}); err != nil {
		t.Fatal(err)
	}
	if pr, err = svc.AddRevision(ctx, p, ana, pr.Number, files("dos", nuevo)); err != nil {
		t.Fatal(err)
	}
	seen, err := svc.LastReviewed(ctx, p, carmen, pr.Number)
	if err != nil {
		t.Fatal(err)
	}
	if k, _ := seen[pr.Number].Since(0); k != 1 {
		t.Fatalf("carmen comentó la versión 1: %+v", seen)
	}
	if seen, err = svc.LastReviewed(ctx, p, ana, pr.Number); err != nil || !seen[pr.Number].Own {
		t.Fatalf("la actual la subió ana: %+v %v", seen, err)
	}

	compare := func(from int) map[string]proposals.ComparedFile {
		t.Helper()
		c, err := svc.Compare(ctx, p, pr, from, "")
		if err != nil || c.Why != "" {
			t.Fatalf("comparar desde %d: %q %v", from, c.Why, err)
		}
		out := map[string]proposals.ComparedFile{}
		for _, f := range c.Files {
			out[f.Path] = f
		}
		return out
	}
	got := compare(1)
	if f := got["README.md"]; f.Op != "modify" || f.Mixed || !strings.Contains(f.Diff, "-uno\n+dos\n") {
		t.Fatalf("README: %+v", f)
	}
	if f := got["nuevo.txt"]; f.Op != "add" || f.Mixed || len(got) != 2 {
		t.Fatalf("nuevo.txt: %+v (%d archivos)", f, len(got))
	}

	// Por celdas se piden las dos versiones de un archivo: juntadas aquí, o como se guardó.
	for path, want := range map[string][2]string{"README.md": {"# app\nuno\n", "# app\ndos\n"}, "nuevo.txt": {"", "hola\n"}} {
		sides, mixed, found, err := svc.CompareFileSides(ctx, p, pr, 1, path, 1<<20)
		if err != nil || !found || mixed || sides.Why != "" || string(sides.Before) != want[0] || string(sides.After) != want[1] {
			t.Fatalf("%s: %+v %v %v %v", path, sides, mixed, found, err)
		}
	}
	if _, _, found, err := svc.CompareFileSides(ctx, p, pr, 1, "main.go", 1<<20); found || err != nil {
		t.Fatalf("lo que ninguna versión toca no sale: %v %v", found, err)
	}

	// La versión 3 quita el archivo nuevo: entre la 2 y la 3 solo cambia eso.
	if pr, err = svc.AddRevision(ctx, p, ana, pr.Number, files("dos")); err != nil {
		t.Fatal(err)
	}
	if got = compare(2); len(got) != 1 || got["nuevo.txt"].Op != "delete" {
		t.Fatalf("2 a 3: %+v", got)
	}
	if !svc.SameFiles(ctx, pr, 1, 1) || svc.SameFiles(ctx, pr, 2, 3) {
		t.Fatal("SameFiles no distingue las versiones")
	}

	// El tronco cambia el README. La versión 4 lo deja igual que la 3 y añade un archivo que el tronco no tocó: solo sale ese, sin
	// marca, y lo que el tronco cambió en archivos que ninguna versión toca no aparece.
	fj.seed("app", map[string]string{"README.md": "# aplicación\n", "main.go": "package main // tronco\n", "lib/util.go": "package lib\n"})
	util := proposals.FileInput{Path: "lib/util.go", Content: []byte("package lib\n// util\n")}
	if pr, err = svc.AddRevision(ctx, p, ana, pr.Number, files("dos", util)); err != nil {
		t.Fatal(err)
	}
	if got = compare(3); len(got) != 1 || got["lib/util.go"].Op != "modify" || got["lib/util.go"].Mixed {
		t.Fatalf("3 a 4: %+v", got)
	}
	// La 5 parte del README nuevo: comparada con la 3, trae también lo del tronco, y se dice.
	rebased := proposals.Input{Title: "Guía", Files: []proposals.FileInput{{Path: "README.md", Content: []byte("# aplicación\ndos\n")}, util}}
	if pr, err = svc.AddRevision(ctx, p, ana, pr.Number, rebased); err != nil {
		t.Fatal(err)
	}
	if f := compare(3)["README.md"]; !f.Mixed {
		t.Fatalf("README cambió en el tronco: %+v", f)
	}

	for _, from := range []int{0, pr.Rev, pr.Rev + 1} {
		if _, err := svc.Compare(ctx, p, pr, from, ""); !proposals.IsUserError(err) {
			t.Fatalf("desde %d debía negarse: %v", from, err)
		}
	}
}

func TestCompareFreedVersion(t *testing.T) {
	ctx, svc, p, _, ana, _, pool := newEnv(t)
	pr, err := svc.Create(ctx, p, ana, readme("uno"))
	if err != nil {
		t.Fatal(err)
	}
	if pr, err = svc.AddRevision(ctx, p, ana, pr.Number, readme("dos")); err != nil {
		t.Fatal(err)
	}
	// Como deja liberar.go una versión anterior: sin filas.
	if _, err := pool.Exec(ctx, "DELETE FROM proposal_changes WHERE revision_id = (SELECT id FROM proposal_revisions WHERE proposal_id = $1 AND rev = 1)", pr.ID); err != nil {
		t.Fatal(err)
	}
	c, err := svc.Compare(ctx, p, pr, 1, "")
	if err != nil || c.Why == "" || len(c.Files) != 0 {
		t.Fatalf("una versión liberada no se compara: %+v %v", c, err)
	}
}
