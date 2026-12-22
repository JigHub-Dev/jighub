package proposals_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"jighub/internal/proposals"
	"jighub/internal/udiff"
)

// El parche que se descarga se puede volver a leer y aplicar: es el mismo cambio.
func TestPatchRoundTrip(t *testing.T) {
	ctx := context.Background()
	old, next := "uno\ndos\ntres\n", "uno\nDOS\ntres" // el último cambio quita además el salto final
	body, err := proposals.Patch([]proposals.Change{
		{Path: "a.txt", Op: "modify", Diff: udiff.Make(ctx, old, next).Text},
		{Path: "con espacio.txt", Op: "add", Diff: udiff.Make(ctx, "", "hola\n").Text},
		{Path: "fuera.sh", Op: "delete", Executable: true, Diff: udiff.Make(ctx, "x\n", "").Text},
		{Path: "nuevo.md", OldPath: "viejo.md", Op: "rename", BaseHash: "h", NewHash: "h"},
		{Path: "foto.png", Op: "modify", Binary: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"new file mode 100644\n", "+++ b/con espacio.txt\t\n", "deleted file mode 100755\n",
		"rename from viejo.md\nrename to nuevo.md\n", "Binary files a/foto.png and b/foto.png differ\n"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("falta %q en\n%s", want, body)
		}
	}
	files, err := udiff.ParsePatch(string(body))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 5 {
		t.Fatalf("archivos: %d", len(files))
	}
	for i, want := range []struct{ path, op string }{{"a.txt", "modify"}, {"con espacio.txt", "add"}, {"fuera.sh", "delete"}, {"nuevo.md", "rename"}, {"foto.png", "modify"}} {
		if files[i].Path != want.path || files[i].Op != want.op {
			t.Errorf("archivo %d: %s %s, quería %s %s", i, files[i].Op, files[i].Path, want.op, want.path)
		}
	}
	got, err := udiff.Apply(old, files[0].Hunks)
	if err != nil || got != next {
		t.Fatalf("aplicar: %q %v", got, err)
	}
}

// Sin la copia no hay parche: uno a medias parecería el cambio entero.
func TestPatchOfPurgedFile(t *testing.T) {
	_, err := proposals.Patch([]proposals.Change{{Path: "a.txt", Op: "modify", Added: 1, Removed: 1, BaseHash: "a", NewHash: "b", Purged: true}})
	if err == nil || !proposals.IsUserError(err) {
		t.Fatalf("error: %v", err)
	}
}

// El nombre y el título no pueden colar cabeceras de correo, y no sale ninguna dirección de verdad.
func TestPatchMail(t *testing.T) {
	head := proposals.PatchMail(proposals.Proposal{Title: "Uno\r\nBcc: x@y.z", Author: proposals.Person{Handle: "Ana<a@b.c>"}, CreatedAt: time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)})
	for _, want := range []string{"From: Anaa@b.c <anaab.c@jighub.invalid>\n", "Subject: [PATCH] Uno Bcc: x@y.z\n", "Date: Tue, 22 Dec 2026 10:00:00 +0000\n"} {
		if !strings.Contains(head, want) {
			t.Errorf("falta %q en\n%s", want, head)
		}
	}
}
