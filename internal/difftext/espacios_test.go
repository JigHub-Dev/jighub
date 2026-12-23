package difftext

import "testing"

// Los primeros casos son los de web/test/espacios.test.mjs: la web y la API ocultan lo mismo.
func TestTrim(t *testing.T) {
	const noEOL = "\\ No newline at end of file\n"
	const full = FullContext
	cases := []struct {
		name    string
		diff    string
		space   bool
		context int
		want    string
		hidden  int
	}{
		{"solo cambió la sangría", "@@ -3 +4 @@\n-x = 1\n+    x = 1\n", true, full, "", 1},
		{"la línea oculta queda con el texto nuevo", "@@ -1,2 +1,2 @@\n-x = 1\n-a\n+    x = 1\n+b\n", true, full,
			"@@ -1,2 +1,2 @@\n     x = 1\n-a\n+b\n", 1},
		{"lo que cambió de verdad se queda en su sitio", "@@ -1,3 +1,3 @@\n-a\n-b\n-c\n+nueva\n+ b\n+C\n", true, full,
			"@@ -1,3 +1,3 @@\n-a\n+nueva\n  b\n-c\n+C\n", 1},
		{"quitar el salto final no es un cambio", "@@ -1 +1 @@\n-a\n" + noEOL + "+a\n", true, full, "", 1},
		{"con un cambio de verdad el aviso se queda", "@@ -1 +1 @@\n-a\n+b\n" + noEOL, true, full, "@@ -1 +1 @@\n-a\n+b\n" + noEOL, 0},
		{"no empareja entre bloques distintos", "@@ -1,2 +1,2 @@\n-a\n sigue\n+a\n", true, full, "@@ -1,2 +1,2 @@\n-a\n sigue\n+a\n", 0},
		{"un espacio de no separación sí es un cambio", "@@ -1 +1 @@\n-a b\n+a\u00a0b\n", true, full, "@@ -1 +1 @@\n-a b\n+a\u00a0b\n", 0},
		{"un tramo sin cambios se quita y el otro conserva sus números",
			"--- a/f\n+++ b/f\n@@ -1 +1 @@\n-a\n+ a\n@@ -20,2 +20,2 @@\n c\n-d\n+D\n", true, full,
			"--- a/f\n+++ b/f\n@@ -20,2 +20,2 @@\n c\n-d\n+D\n", 1},
		{"sin contexto se parte en dos", "@@ -1,5 +1,5 @@\n-a\n+A\n b\n c\n d\n-e\n+E\n", false, 0,
			"@@ -1 +1 @@\n-a\n+A\n@@ -5 +5 @@\n-e\n+E\n", 0},
		{"una línea de contexto", "@@ -1,5 +1,5 @@\n-a\n+A\n b\n c\n d\n-e\n+E\n", false, 1,
			"@@ -1,2 +1,2 @@\n-a\n+A\n b\n@@ -4,2 +4,2 @@\n d\n-e\n+E\n", 0},
		{"solo añadidos sin contexto", "@@ -1,2 +1,3 @@\n a\n+x\n b\n", false, 0, "@@ -1,0 +2 @@\n+x\n", 0},
		{"la línea oculta también cuenta como contexto", "@@ -1,3 +1,3 @@\n-a\n-b\n-c\n+A\n+ b\n+ c\n", true, 0,
			"@@ -1 +1 @@\n-a\n+A\n", 2},
		{"un diff cortado vuelve tal cual", "@@ -1,9 +1,9 @@\n-a\n+ a\n", true, 0, "@@ -1,9 +1,9 @@\n-a\n+ a\n", 0},
		{"algo que no es un tramo vuelve tal cual", "@@ -1 +1 @@\n-a\n+ a\n(cortado)\n", true, full, "@@ -1 +1 @@\n-a\n+ a\n(cortado)\n", 0},
		{"vacío", "", true, full, "", 0},
	}
	for _, c := range cases {
		got, hidden := Trim(c.diff, c.space, c.context)
		if got != c.want || hidden != c.hidden {
			t.Errorf("%s: Trim = %q, %d; quiero %q, %d", c.name, got, hidden, c.want, c.hidden)
		}
	}
}
