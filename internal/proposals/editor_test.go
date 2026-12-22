package proposals_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"jighub/internal/proposals"
)

func filesAt(ctx context.Context, t *testing.T, svc *proposals.Service, pr proposals.Proposal, rev int) map[string]proposals.Change {
	t.Helper()
	changes, err := svc.Files(ctx, pr, rev)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]proposals.Change{}
	for _, c := range changes {
		out[c.Path] = c
	}
	return out
}

func text(path, content string) proposals.FileInput {
	return proposals.FileInput{Path: path, Content: []byte(content)}
}

// El formulario de una versión nueva enseña tres archivos de texto: subir desde él conserva los demás.
func TestSubirDesdeElFormularioNoDescartaLoQueNoEnsena(t *testing.T) {
	ctx, svc, p, fj, ana, _, _ := newEnv(t)
	run := text("a.txt", "a\n")
	run.Executable = true
	pr, err := svc.Create(ctx, p, ana, proposals.Input{Title: "Seis", Files: []proposals.FileInput{
		{Path: "0.bin", Content: []byte{0, 1, 2}}, run, text("b.txt", "b\n"), text("c.txt", "c\n"), text("d.txt", "d\n"), text("README.md", "# app\nmás\n"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	full, _, err := svc.ContentsOnTip(ctx, p, pr)
	if err != nil {
		t.Fatal(err)
	}
	var seen []string
	for _, f := range full {
		if !f.Hidden {
			seen = append(seen, f.Path)
		}
	}
	if !slices.Equal(seen, []string{"a.txt", "b.txt", "c.txt"}) {
		t.Fatalf("enseña %v", seen)
	}
	upload := func(rev int, base uint64, files ...proposals.FileInput) error {
		in := proposals.Input{BaseTx: base, Files: files, FromEditor: true, RequireBase: true}
		in.Expect(rev)
		_, err := svc.AddRevision(ctx, p, ana, pr.Number, in)
		return err
	}
	before := filesAt(ctx, t, svc, pr, 1)
	// Cambia a.txt y quita c.txt, que sí se veía.
	if err := upload(1, pr.BaseTx, text("a.txt", "A\n"), text("b.txt", "b\n")); err != nil {
		t.Fatal(err)
	}
	now, err := svc.Get(ctx, p, pr.Number)
	if err != nil {
		t.Fatal(err)
	}
	after := filesAt(ctx, t, svc, now, 2)
	if len(after) != 5 || after["c.txt"].Path != "" || after["a.txt"].NewHash == before["a.txt"].NewHash || !after["a.txt"].Executable {
		t.Fatalf("versión 2: %+v", after)
	}
	for _, path := range []string{"0.bin", "b.txt", "d.txt", "README.md"} {
		if after[path].NewHash != before[path].NewHash {
			t.Fatalf("%s no se conservó: %+v", path, after[path])
		}
	}
	// El tronco cambia uno que ahora no se ve: conservarlo lo pisaría, así que no se sube nada.
	fj.seed("app", map[string]string{"README.md": "# otro\n", "main.go": "package main\n", "lib/util.go": "package lib\n"})
	err = upload(2, pr.BaseTx+1, text("a.txt", "A\n"), text("b.txt", "b\n"), text("d.txt", "d\n"))
	if !proposals.IsUserError(err) || !strings.Contains(err.Error(), "README.md") {
		t.Fatalf("choque en lo que no se ve: %v", err)
	}
	if now, err = svc.Get(ctx, p, pr.Number); err != nil || now.Rev != 2 {
		t.Fatalf("no debía entrar: %+v %v", now, err)
	}
}

// Un renombre sale con su ruta nueva, o no sale: en los dos casos la ruta de antes se sigue borrando.
func TestSubirDesdeElFormularioConservaUnRenombre(t *testing.T) {
	ctx, svc, p, _, ana, _, _ := newEnv(t)
	patch := ""
	for _, n := range []string{"a", "b", "c"} {
		patch += "diff --git a/" + n + ".txt b/" + n + ".txt\nnew file mode 100644\n--- /dev/null\n+++ b/" + n + ".txt\n@@ -0,0 +1 @@\n+" + n + "\n"
	}
	patch += "diff --git a/lib/util.go b/lib/nuevo.go\nrename from lib/util.go\nrename to lib/nuevo.go\n"
	pr, err := svc.Create(ctx, p, ana, proposals.Input{Title: "Renombra", Patch: patch})
	if err != nil {
		t.Fatal(err)
	}
	in := proposals.Input{BaseTx: pr.BaseTx, Files: []proposals.FileInput{text("a.txt", "A\n"), text("b.txt", "b\n"), text("c.txt", "c\n")}, FromEditor: true}
	in.Expect(1)
	next, err := svc.AddRevision(ctx, p, ana, pr.Number, in)
	if err != nil {
		t.Fatal(err)
	}
	got := filesAt(ctx, t, svc, next, 2)
	if len(got) != 5 || got["lib/nuevo.go"].Op != "add" || got["lib/util.go"].Op != "delete" {
		t.Fatalf("versión 2: %+v", got)
	}
}
