package udiff_test

import (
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
