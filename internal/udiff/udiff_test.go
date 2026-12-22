package udiff

import (
	"context"
	"math/rand"
	"strings"
	"testing"
	"time"
)

func TestMakeApplyRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	words := []string{"a", "b", "c", "d", "e", "f", "", "uno", "dos"}
	gen := func() string {
		n := rng.Intn(30)
		var sb strings.Builder
		for i := 0; i < n; i++ {
			sb.WriteString(words[rng.Intn(len(words))])
			if i < n-1 || rng.Intn(3) > 0 {
				sb.WriteByte('\n')
			}
		}
		return sb.String()
	}
	for i := 0; i < 400; i++ {
		a, b := gen(), gen()
		r := Make(context.Background(), a, b)
		if a == b {
			if r.Text != "" {
				t.Fatalf("textos iguales con diff: %q", r.Text)
			}
			continue
		}
		got, err := Apply(a, r.Text)
		if err != nil {
			t.Fatalf("caso %d: %v\nviejo=%q\nnuevo=%q\ndiff:\n%s", i, err, a, b, r.Text)
		}
		if got != b {
			t.Fatalf("caso %d: aplicar no da el nuevo\nviejo=%q\nnuevo=%q\nobtuve=%q\ndiff:\n%s", i, a, b, got, r.Text)
		}
	}
}

func TestMakeShape(t *testing.T) {
	r := Make(context.Background(), "a\nb\nc\n", "a\nB\nc\n")
	want := "@@ -1,3 +1,3 @@\n a\n-b\n+B\n c\n"
	if r.Text != want || r.Added != 1 || r.Removed != 1 {
		t.Fatalf("diff inesperado: %q (+%d -%d)", r.Text, r.Added, r.Removed)
	}
	n := Make(context.Background(), "", "x\ny\n")
	if n.Text != "@@ -0,0 +1,2 @@\n+x\n+y\n" {
		t.Fatalf("archivo nuevo: %q", n.Text)
	}
}

func TestApplyShiftedAndRejected(t *testing.T) {
	base := "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n"
	changed := strings.Replace(base, "8\n", "ocho\n", 1)
	patch := Make(context.Background(), base, changed).Text
	// El tronco añadió dos líneas arriba: el tramo se encuentra desplazado.
	moved := "x\ny\n" + base
	got, err := Apply(moved, patch)
	if err != nil || got != "x\ny\n"+changed {
		t.Fatalf("desplazado: %v %q", err, got)
	}
	// El tronco tocó la misma línea: no encaja y se rechaza.
	if _, err := Apply(strings.Replace(base, "8\n", "otro\n", 1), patch); err == nil {
		t.Fatal("debía rechazar un tramo que choca")
	}
}

func TestParsePatch(t *testing.T) {
	p := "diff --git a/src/a.txt b/src/a.txt\nindex 1..2 100644\n--- a/src/a.txt\n+++ b/src/a.txt\n@@ -1,2 +1,2 @@\n x\n-y\n+z\n" +
		"diff --git a/nuevo.txt b/nuevo.txt\nnew file mode 100755\n--- /dev/null\n+++ b/nuevo.txt\n@@ -0,0 +1 @@\n+hola\n" +
		"diff --git a/viejo.txt b/viejo.txt\ndeleted file mode 100644\n--- a/viejo.txt\n+++ /dev/null\n@@ -1 +0,0 @@\n-adiós\n"
	fs, err := ParsePatch(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) != 3 || fs[0].Op != "modify" || fs[0].Path != "src/a.txt" || fs[1].Op != "add" || fs[1].Mode != "100755" || fs[2].Op != "delete" || fs[2].Path != "viejo.txt" {
		t.Fatalf("parche mal leído: %+v", fs)
	}
	got, err := Apply("x\ny\n", fs[0].Hunks)
	if err != nil || got != "x\nz\n" {
		t.Fatalf("aplicar tramo del primer archivo: %v %q", err, got)
	}
	// diff -u sin «diff --git».
	u := "--- viejo\t2026-01-01\n+++ nuevo\t2026-01-02\n@@ -1 +1 @@\n-a\n+b\n"
	fs, err = ParsePatch(u)
	if err != nil || len(fs) != 1 || fs[0].Path != "nuevo" || fs[0].Op != "rename" {
		t.Fatalf("diff -u: %v %+v", err, fs)
	}
	for _, bad := range []string{"--- a/../x\n+++ b/../x\n@@ -1 +1 @@\n-a\n+b\n", "--- /dev/null\n+++ b/.jig/x\n@@ -0,0 +1 @@\n+a\n", "hola"} {
		if _, err := ParsePatch(bad); err == nil {
			t.Fatalf("debía rechazar %q", bad)
		}
	}
}

// La firma de `git format-patch` («-- » y la versión) y las cabeceras de un segundo `diff -u` empiezan como líneas borradas: el
// parche se rechazaba con «no encaja».
func TestParsePatchAfterLastHunk(t *testing.T) {
	signed := "From 1 Mon Sep 17 00:00:00 2001\nSubject: [PATCH] x\n---\n a.txt | 2 +-\n\ndiff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1,2 +1,2 @@\n x\n-y\n+z\n-- \n2.43.0\n\n"
	two := "--- a.txt\n+++ a.txt\n@@ -1,2 +1,2 @@\n x\n-y\n+z\n--- b.txt\n+++ b.txt\n@@ -1 +1 @@\n-a\n+b\n"
	for patch, files := range map[string]int{signed: 1, two: 2} {
		fs, err := ParsePatch(patch)
		if err != nil || len(fs) != files {
			t.Fatalf("%q: %v %+v", patch, err, fs)
		}
		if got, err := Apply("x\ny\n", fs[0].Hunks); err != nil || got != "x\nz\n" {
			t.Fatalf("%q: %v %q", patch, err, got)
		}
		if files == 2 {
			if got, err := Apply("a\n", fs[1].Hunks); err != nil || got != "b\n" || fs[1].Path != "b.txt" {
				t.Fatalf("segundo archivo: %v %q %+v", err, got, fs[1])
			}
		}
	}
	// Borrar la línea «- » dentro de un tramo sigue siendo borrarla.
	fs, err := ParsePatch("--- a\n+++ a\n@@ -1,2 +1 @@\n-- \n x\n")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Apply("- \nx\n", fs[0].Hunks); err != nil || got != "x\n" {
		t.Fatalf("línea «- »: %v %q", err, got)
	}
}

// attack comprueba que una comparación termina en menos de un segundo.
func attack(t *testing.T, name, a, b string) Result {
	t.Helper()
	start := time.Now()
	r := Make(context.Background(), a, b)
	if d := time.Since(start); d > time.Second {
		t.Fatalf("%s: tardó %s", name, d)
	}
	return r
}

// Ataque: 1 MiB de saltos de línea (un millón de líneas) bloqueaba un núcleo durante minutos.
func TestMakeAttackNewlines(t *testing.T) {
	bomb := strings.Repeat("\n", 1<<20)
	for name, pair := range map[string][2]string{
		"archivo nuevo":  {"", bomb},
		"sobre otro":     {"x\n", bomb},
		"reescrito":      {bomb, "x\n" + bomb + "y\n"},
		"borrado entero": {bomb, ""},
	} {
		if r := attack(t, name, pair[0], pair[1]); !r.Skipped || r.Text != "" {
			t.Fatalf("%s: debía decir que no lo compara: %+v", name, r.Skipped)
		}
	}
}

// Ataque por debajo del tope de líneas: todas las líneas nuevas sin pareja (el caso del bucle cuadrático).
func TestMakeAttackUnmatchedLines(t *testing.T) {
	n := MaxLines - 1
	if r := attack(t, "nuevo", "", strings.Repeat("\n", n)); r.Skipped || r.Added != n {
		t.Fatalf("archivo nuevo en el tope: +%d skipped=%v", r.Added, r.Skipped)
	}
	attack(t, "reescrito", strings.Repeat("a\n", n), strings.Repeat("b\n", n))
	attack(t, "rachas", "c\n"+strings.Repeat("a\n", n-2), strings.Repeat(strings.Repeat("a\n", 499)+"b\n", n/500)+"d\n")
}

// Ataque: un tramo enorme que no encaja en ningún desplazamiento, y una cabecera con una línea desbordante.
func TestApplyAttack(t *testing.T) {
	base := strings.Repeat("\n", 200_000)
	patch := "@@ -1 +1 @@\n" + strings.Repeat(" \n", 150_000) + "-no está\n+x\n"
	start := time.Now()
	if _, err := Apply(base, patch); err == nil {
		t.Fatal("no debía encajar")
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("tardó %s", d)
	}
	if _, err := Apply("a\n", "@@ -9223372036854775807 +1 @@\n-z\n+y\n"); err == nil {
		t.Fatal("una línea desbordante no debía encajar")
	}
}
