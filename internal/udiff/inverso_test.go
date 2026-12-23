package udiff

import (
	"errors"
	"testing"

	"jighub/internal/jigd"
)

const dosTramos = "--- a/a.txt\n+++ b/a.txt\n@@ -1,3 +1,3 @@\n uno\n-dos\n+DOS\n tres\n@@ -10,2 +10,3 @@\n diez\n+nueva\n once\n"

func TestDeshacerUnTramo(t *testing.T) {
	files := []jigd.FileDiff{{Path: "a.txt", Op: "modify", Diff: dosTramos}}
	now := "uno\nDOS\ntres\n4\n5\n6\n7\n8\n9\ndiez\nnueva\nonce\n"

	one, err := Pick(files, "a.txt", 11, false)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Apply(now, Reverse(one)[0].Diff)
	if want := "uno\nDOS\ntres\n4\n5\n6\n7\n8\n9\ndiez\nonce\n"; err != nil || got != want {
		t.Fatalf("un tramo: %q %v", got, err)
	}
	got, err = Apply(now, Reverse(files)[0].Diff)
	if want := "uno\ndos\ntres\n4\n5\n6\n7\n8\n9\ndiez\nonce\n"; err != nil || got != want {
		t.Fatalf("el archivo: %q %v", got, err)
	}
	if _, err := Pick(files, "a.txt", 7, false); !errors.Is(err, ErrNoHunk) {
		t.Fatalf("línea fuera: %v", err)
	}
}

func TestDeshacerAltaBorradoYRenombre(t *testing.T) {
	files := Reverse([]jigd.FileDiff{
		{Path: "n.txt", Op: "add", Added: 1, Diff: "--- /dev/null\n+++ b/n.txt\n@@ -0,0 +1 @@\n+hola\n\\ No newline at end of file\n"},
		{Path: "v.txt", Op: "delete", Removed: 1, Diff: "--- a/v.txt\n+++ /dev/null\n@@ -1 +0,0 @@\n-adiós\n"},
		{Path: "b.txt", OldPath: "a.txt", Op: "rename"},
	})
	parsed, err := ParsePatch(string(GitPatch(files)))
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed) != 3 || parsed[0].Op != "delete" || parsed[1].Op != "add" || parsed[2].Path != "a.txt" || parsed[2].OldPath != "b.txt" {
		t.Fatalf("%+v", parsed)
	}
	if got, err := Apply("", parsed[1].Hunks); err != nil || got != "adiós\n" {
		t.Fatalf("vuelve lo borrado: %q %v", got, err)
	}
	if got, err := Apply("hola", parsed[0].Hunks); err != nil || got != "" {
		t.Fatalf("se va lo creado: %q %v", got, err)
	}
}
