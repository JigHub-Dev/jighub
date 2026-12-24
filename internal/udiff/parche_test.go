package udiff_test

import (
	"encoding/json"
	"strings"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/udiff"
)

func TestParcheDeUnCambio(t *testing.T) {
	out := string(udiff.GitPatch([]jigd.FileDiff{
		{Path: "a.txt", Op: "add", Diff: "@@ -0,0 +1 @@\n+x\n"},
		{Path: "b con espacio.txt", OldPath: "b.txt", Op: "rename"},
		{Path: "c.bin", Op: "modify", Binary: true, Note: "archivo binario"},
		{Path: "d.txt", Op: "modify", Diff: "--- a/d.txt\n+++ b/d.txt\n@@ -1 +1 @@\n-x\n+y"},
	}))
	for _, want := range []string{
		"diff --git a/a.txt b/a.txt\nnew file mode 100644\n--- /dev/null\n+++ b/a.txt\n@@",
		"rename from b.txt\nrename to b con espacio.txt\n",
		"Binary files a/c.bin and b/c.bin differ\n",
		"diff --git a/d.txt b/d.txt\n--- a/d.txt\n+++ b/d.txt\n",
		"+y\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
	if strings.Count(out, "--- a/d.txt") != 1 {
		t.Errorf("cabecera repetida:\n%s", out)
	}
}

// Un archivo vacío no lleva la línea de binario (git no la aplica) y uno que no está en UTF-8 no se aplica a medias.
func TestParcheDeUnVacioYDeUnLatin1(t *testing.T) {
	var vacio jigd.FileDiff
	in := `{"path":"e.py","op":"add","note":"sin diferencias de contenido (solo cambió el permiso de ejecución)"}`
	if err := json.Unmarshal([]byte(in), &vacio); err != nil {
		t.Fatal(err)
	}
	if got, want := string(udiff.GitPatch([]jigd.FileDiff{vacio})), "diff --git a/e.py b/e.py\nnew file mode 100644\n"; got != want {
		t.Errorf("vacío: %q, quería %q", got, want)
	}
	out := string(udiff.GitPatch([]jigd.FileDiff{{Path: "l.txt", Op: "modify", Diff: "@@ -1 +1 @@\n-a\uFFFDo\n+x\n"}}))
	if strings.Contains(out, "\uFFFD") || !strings.Contains(out, "(no está en UTF-8)") || !strings.Contains(out, "Binary files a/l.txt and b/l.txt differ") {
		t.Errorf("latin-1:\n%s", out)
	}
}
