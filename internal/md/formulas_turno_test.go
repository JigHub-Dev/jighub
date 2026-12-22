package md

import (
	"strings"
	"testing"
)

// El turno cuenta como «lleva fórmulas» lo que el analizador dibuja, con su misma regla: la consola y los precios no.
func TestPuedeLlevarFormulas(t *testing.T) {
	for src, want := range map[string]bool{
		// Fórmulas.
		"$x$": true, "vale $a+b$.": true, "$$x$$": true, "$$\nx\n$$": true, "> $$\n> x\n> $$": true, "- $$\n  x\n  $$": true,
		"a $$y$$ b": true, "```math\nx\n```": true, "~~~ MATH\nx\n~~~": true, "> ````Math {a}\n> x\n> ````": true,
		"cuesta $5 pero $x$ no": true, "(${A}${B})": true,
		// Consola.
		"$HOME y $PATH": false, "export PATH=$HOME/bin:$PATH": false, "echo \"$a/$b\"": false, "cp $(pwd) $(date)": false,
		"```sh\necho $HOME $USER\nkill $$\n```": false, "$ ls\n$ cd /tmp": false, "awk '{print $1, $2}'": false, "\\$x$": false,
		// Precios.
		"cuesta $5": false, "entre $5 y $10": false, "$5-$10": false, "US$5 o US$10": false, "5$ y 10$": false,
		// Sueltos.
		"```sh\nls\n```": false, "math sin bloque": false, "`math` y ```": false, "$$\nsin cierre": false, "": false,
	} {
		if got := mayHaveFormulas([]byte(src)); got != want {
			t.Errorf("%q: %v, se esperaba %v", src, got, want)
		}
		out, err := renderRichWithHere([]byte(src), nil, RichOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if !want && strings.Contains(out, "<math") {
			t.Errorf("%q pinta una fórmula y no cuenta", src)
		}
	}
}

// Lo que no se sabe sin analizar (qué va dentro de código) se da por fórmula: de más sí, de menos nunca.
func TestPuedeLlevarFormulasDeMas(t *testing.T) {
	for _, src := range []string{"`$x$`", "```\n$x$\n```"} {
		if !mayHaveFormulas([]byte(src)) {
			t.Errorf("%q: se dejó pasar", src)
		}
	}
}
