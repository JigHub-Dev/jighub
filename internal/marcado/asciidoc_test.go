package marcado

import (
	"strings"
	"testing"
)

func TestFromAsciiDoc(t *testing.T) {
	src := `= Título
:toc:
:base: https://e.example

image:{base}/p.svg["pypi",link={base}/p]

== Uso

Un *negrita*, _cursiva_, ` + "`código`" + `, {base}/a[enlace] y un <script> con a_b_c.

[source,java]
----
int x = *1*;
----

NOTE: Ojo.

* uno
** dos
. tres
* [x] hecho

|===
|A |B

|1 |2
|===

// comentario
++++
<b>no</b>
++++
`
	got := string(FromAsciiDoc([]byte(src)))
	for _, want := range []string{
		"\n# Título\n", "\n[TOC]\n", "[![pypi](<https://e.example/p.svg>)](<https://e.example/p>)", "\n## Uso\n",
		"Un **negrita**, *cursiva*, `código`, [enlace](<https://e.example/a>) y un \\<script> con a\\_b\\_c.",
		"```java\nint x = *1*;\n```", "> [!NOTE]\n> Ojo.", "- uno\n   - dos\n1. tres\n- [x] hecho",
		"| A | B |\n| --- | --- |\n| 1 | 2 |",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en:\n%s", want, got)
		}
	}
	if strings.Contains(got, "comentario") || strings.Contains(got, "<b>") {
		t.Errorf("sobra:\n%s", got)
	}
}

func TestAsciiDocHostil(t *testing.T) {
	big := ":a: " + strings.Repeat("x", maxAttrValue) + "\n\n" + strings.Repeat("{a} ", 20_000)
	if n := len(FromAsciiDoc([]byte(big))); n > len(big)+maxAdded+64<<10 {
		t.Errorf("los atributos repetidos pasan el tope: %d", n)
	}
	if n := len(FromAsciiDoc([]byte(strings.Repeat("====\n_____\n", 500)))); n > 1<<20 {
		t.Errorf("los bloques anidados crecen: %d", n)
	}
	for _, s := range []string{"", "|===", "----", "[source]", "*", "**", "<<", "image:[", "link:[", "= ", "{", "+++"} {
		FromAsciiDoc([]byte(s))
	}
}
