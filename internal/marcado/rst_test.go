package marcado

import (
	"strings"
	"testing"
)

func TestFromRST(t *testing.T) {
	src := `=====
Título
=====

|pypi|

.. contents::

Uso
---

Un párrafo con ` + "``código``" + `, **negrita**, un ` + "`enlace <https://e.example/a_b>`_" + `, doc_ y un <script>.
Instala así::

    pip install *nada*

.. code-block:: python

   print("hola")

.. warning::

   Cuidado.

#. uno
#. dos

+---+---+
| a | b |
+---+---+

.. _doc: docs/index.rst
.. |pypi| image:: https://img.example/p.svg
   :target: https://pypi.example/p
.. un comentario que no sale
`
	got := string(FromRST([]byte(src)))
	for _, want := range []string{
		"\n# Título\n", "\n## Uso\n", "[![pypi](<https://img.example/p.svg>)](<https://pypi.example/p>)", "\n[TOC]\n",
		"`código`, **negrita**, un [enlace](<https://e.example/a_b>), [doc](<docs/index.rst>) y un \\<script>.",
		"Instala así:\n", "```\npip install *nada*\n```", "```python\nprint(\"hola\")\n```", "> [!WARNING]\n> Cuidado.",
		"1. uno\n1. dos", "```\n+---+---+\n| a | b |\n+---+---+\n```",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en:\n%s", want, got)
		}
	}
	if strings.Contains(got, "comentario") || strings.Contains(got, ".. _doc") {
		t.Errorf("sobra:\n%s", got)
	}
}

func TestEntradaHostil(t *testing.T) {
	refs := ".. _a: https://e.example/" + strings.Repeat("x", 2000) + "\n\n" + strings.Repeat("a_ ", 20_000)
	if n := len(FromRST([]byte(refs))); n > len(refs)+maxAdded+64<<10 {
		t.Errorf("las referencias repetidas pasan el tope: %d", n)
	}
	deep := ""
	for i := range 200 {
		deep += strings.Repeat(" ", i) + "x\n\n"
	}
	if n := len(FromRST([]byte(deep))); n > 1<<20 {
		t.Errorf("el sangrado anidado crece: %d", n)
	}
	for _, s := range []string{"", "::", "..", "|", "`", "**", ":a:`", "=====", "- ", "\x00\xff"} {
		FromRST([]byte(s))
	}
}
