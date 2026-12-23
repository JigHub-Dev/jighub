package revisarenlaces

import (
	"context"
	"testing"
)

func TestCheck(t *testing.T) {
	docs := map[string]string{
		"README.md": "# x\n\n[bien](docs/a.md) [carpeta](docs/) [sección](#x) [fuera](https://example.com/no.md)\n" +
			"[issues](../../issues) [sitio](/a/b) [correo](mailto:a@b.c)\n\n[roto](docs/b.md)\n![img](Docs/a.md)\n`[en código](no.md)`\n",
		"docs/a.md":                "# Guía de uso\n[arriba](../README.md#x) [línea](a.md#L3) [bien](#guía-de-uso) [movido](../main.go)\n",
		"node_modules/x/README.md": "[roto](nada.md)",
	}
	files := []string{"README.md", "docs/a.md", "cmd/main.go", "node_modules/x/README.md"}
	// «#x» es el título de README.md; la sección que no está se da aparte.
	docs["README.md"] += "[sin título](docs/a.md#no-existe)\n"
	got := Check(context.Background(), files, func(p string, _ int) ([]byte, bool, bool) {
		b, ok := docs[p]
		return []byte(b), true, ok
	})
	want := []DocBrokenLink{
		{Path: "README.md", Line: 6, Target: "docs/b.md"},
		{Path: "README.md", Line: 7, Target: "Docs/a.md", Suggestion: "docs/a.md"},
		{Path: "README.md", Line: 9, Target: "docs/a.md#no-existe", Section: true},
		{Path: "docs/a.md", Line: 2, Target: "../main.go", Suggestion: "cmd/main.go"},
	}
	if got.Checked != 2 || got.Total != 2 || got.Truncated || len(got.Broken) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i, w := range want {
		if got.Broken[i] != w {
			t.Errorf("%d: %+v", i, got.Broken[i])
		}
	}
}
