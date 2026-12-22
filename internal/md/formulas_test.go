package md

import (
	"strings"
	"sync"
	"testing"
)

func TestFormulasRender(t *testing.T) {
	for _, c := range []struct{ src, tex string }{
		{"Energía $E = mc^2$.", "E = mc^2"},
		{"($a_1$), ¿$x$? y $b_2$", "a_1"},
		{"En línea $$\\sum_{i=1}^n i$$ aquí", `\sum_{i=1}^n i`},
		{"$$\n\\frac{a}{b}\n$$\n", `\frac{a}{b}`},
		{"Texto\n$$\nx\n\ny\n$$\nfin", "x\n\ny"},
		{"> $$\n> x^2\n> $$\n", "x^2"},
		{"- uno\n\n  $$\n  y^2\n  $$\n", "y^2"},
		{"```math\n\\sqrt{2}\n```\n", `\sqrt{2}`},
		{"| a |\n|---|\n| $x+1$ |\n", "x+1"},
		{"## Sobre $\\pi$\n", `\pi`},
	} {
		for name, out := range map[string]string{"readme": render(t, c.src), "conversación": richOf(t, c.src, RichOptions{})} {
			if !strings.Contains(out, "<math") || !strings.Contains(out, `alttext="`+escAttr(c.tex)) || !strings.Contains(out, `<annotation encoding="application/x-tex">`) {
				t.Errorf("%s: %q no salió como fórmula:\n%s", name, c.src, out)
			}
			if strings.Contains(out, "style=") || strings.Contains(out, "jh-tex") || strings.Contains(out, "formula-fallo") {
				t.Errorf("%s: %q: %s", name, c.src, out)
			}
			assertSafe(t, c.src, out)
		}
	}
	if out := render(t, "$$\nx\n$$\n"); !strings.Contains(out, `<div class="formula"><math`) || !strings.Contains(out, `display="block"`) {
		t.Error(out)
	}
}

// Precios, variables de shell y código no son fórmulas.
func TestFormulasFalsePositives(t *testing.T) {
	for _, src := range []string{
		"Cuesta $20,000 y $30,000 al año",
		"Entre $5 y $10",
		"US$ 5 o US$ 10",
		"5$ y 10$",
		"Rango $5-$10",
		"Usa $HOME y $PATH",
		"Ruta $HOME/$USER y $HOME/.config",
		"PATH=$PATH:$HOME/bin",
		"`$x$` en código y `echo $a$`",
		"```sh\necho $x$ $$\n```\n",
		"    $x$ indentado\n",
		"\\$x\\$ escapado",
		"Un $ solo, $ dos $ y $",
		"$$ sin cerrar\n\notro párrafo",
		"$$\nsin cierre",
		"$a `b$` c",
		"$x\ny$ en dos renglones",
		"[enlace](https://ejemplo.test/?a=$b$)",
		"$$$",
		"año$x$",
	} {
		for name, out := range map[string]string{"readme": render(t, src), "conversación": richOf(t, src, RichOptions{})} {
			if strings.Contains(out, "<math") || strings.Contains(out, "formula") {
				t.Errorf("%s: %q salió como fórmula:\n%s", name, src, out)
			}
		}
	}
}

func TestFormulasFallback(t *testing.T) {
	// Lo que no se puede convertir se lee tal cual.
	for _, out := range []string{render(t, "mal $\\frac{1$ escrita"), richOf(t, "mal $\\frac{1$ escrita", RichOptions{})} {
		checkHas(t, out, []string{`<span class="formula-fallo"`, `$\frac{1$`}, []string{"<math"})
	}
	for _, out := range []string{render(t, "$$\n\\noexiste{x}\n$$\n"), richOf(t, "```math\n\\noexiste{x}\n```\n", RichOptions{})} {
		checkHas(t, out, []string{`<code class="language-math">`, `\noexiste{x}`, "</code></pre>"}, []string{"<math"})
	}
	long := "$" + strings.Repeat("x", maxTex+1) + "$"
	if out := richOf(t, long, RichOptions{}); strings.Contains(out, "<math") {
		t.Error("una fórmula desmedida se convirtió")
	}
	many := strings.Repeat("$x$ ", maxFormulas+5)
	if n := strings.Count(richOf(t, many, RichOptions{}), "<math"); n != maxFormulas {
		t.Errorf("fórmulas convertidas: %d", n)
	}
	out, err := RenderReadme([]byte("$x$ y\n\n```math\ny\n```\n"), HTMLOptions{NoMath: true})
	if err != nil {
		t.Fatal(err)
	}
	checkHas(t, out, []string{"$x$", `<code class="language-math">`}, []string{"<math", "formula"})
}

func TestFormulasHostile(t *testing.T) {
	for _, src := range []string{
		`$\href{javascript:alert(1)}{x}$`,
		`$\url{javascript:alert(1)}$`,
		`$\includegraphics{https://fuera.test/x.png}$`,
		`$\class{btn}{x} \id{x}{y} \style{color:red}{x} \data{a=1}{x}$`,
		`$\text{</math><script>alert(1)</script><img src=x onerror=alert(1)>}$`,
		`$\textcolor{"><img src=x onerror=alert(1)>}{x}$`,
		`$\colorbox{red;background:url(//fuera)}{x}$`,
		`$\def\a{\a\a}\a$`,
		`$` + strings.Repeat(`\sqrt{`, 400) + "x" + strings.Repeat(`}`, 400) + `$`,
		`<math><mi href="javascript:alert(1)">x</mi></math>`,
		`<math alttext="x"><mtext><table><mglyph><style><img src=x onerror=alert(1)></style></mglyph></table></mtext></math>`,
		`<math><annotation-xml encoding="text/html"><script>alert(1)</script></annotation-xml></math>`,
		"<math>\n\n$x$\n\n</math>",
		`<jh-tex data-k="1">hola</jh-tex> $x$`,
		"<textarea>\n\n$x$\n",
		`<a href="#" title="$x$">$x$</a>`,
		`![$x$](img.png "$y$")`,
	} {
		for name, out := range map[string]string{"readme": render(t, src), "conversación": richOf(t, src, RichOptions{})} {
			// En una conversación una imagen relativa se queda como está (no hay proyecto contra el que resolverla).
			if name == "readme" || !strings.HasPrefix(src, "![") {
				assertSafe(t, src, out)
			}
			// Como texto escapado sí puede aparecer; como marcado, no.
			for _, bad := range []string{"<script", "<img src=x", `href="javascript:`, `src="https://fuera`, `url(//fuera)"`, `class="btn`, `<jh-tex data-k="`} {
				if strings.Contains(out, bad) {
					t.Errorf("%s: %q deja %q:\n%s", name, src, bad, out)
				}
			}
		}
	}
	// Un hueco escrito por una persona no se llena con nada.
	if out := render(t, `<jh-tex data-k="1">hola</jh-tex>`); strings.Contains(out, "jh-tex") || strings.Contains(out, "<math") {
		t.Error(out)
	}
}

func TestCleanMathML(t *testing.T) {
	for _, src := range []string{
		`<math><maction actiontype="toggle"><mi>x</mi></maction></math>`,
		`<math><mtext><img src=x onerror=alert(1)></mtext></math>`,
		`<math><mtext><a href="javascript:alert(1)">x</a></mtext></math>`,
		`<math><semantics><annotation-xml encoding="text/html"><script>alert(1)</script></annotation-xml></semantics></math>`,
		`<math><mglyph src="x"></mglyph></math>`,
		`<math><mi><svg></svg></mi></math>`,
		`<math></math><script>alert(1)</script>`,
		`<p>hola</p>`,
		``,
	} {
		if out := cleanMathML(src, "x"); out != "" {
			t.Errorf("%q pasó: %s", src, out)
		}
	}
	out := cleanMathML(`<math xmlns="x" href="javascript:alert(1)" onclick="a()" id="y"><mi style="background:url(//fuera);color:#ff0000" class="btn mathcal" mathvariant="&quot;>" xlink:href="x">a</mi></math>`, `a<"b`)
	checkHas(t, out, []string{`alttext="a&lt;&#34;b"`, `class="mathcal"`, `mathcolor="#ff0000"`}, []string{"javascript", "onclick", "id=", "style=", "url(", "btn", "mathvariant", "xlink", "xmlns"})
}

// Las macros de una fórmula no pasan a la siguiente, y varias peticiones a la vez no comparten intérprete.
func TestFormulasIsolation(t *testing.T) {
	if out, _ := texToMathML(`\gdef\jhz{1}\jhz`, false); out == "" {
		t.Fatal("no convirtió")
	}
	if out, _ := texToMathML(`\jhz`, false); out != "" {
		t.Errorf("la macro se quedó: %s", out)
	}
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if out, _ := texToMathML("x_{"+strings.Repeat("1", i+1)+"}", i%2 == 0); out == "" {
				t.Error("no convirtió")
			}
		}()
	}
	wg.Wait()
}

func TestFormulasInTasks(t *testing.T) {
	src := "$$\n- [ ] dentro de la fórmula\n$$\n\n- [ ] sumar $a+b$\n"
	if c := tasksOf([]byte(src)); c.Total != 1 {
		t.Fatalf("casillas: %+v", c)
	}
	checkHas(t, richOf(t, src, taskOpts), []string{`aria-label="sumar $a+b$"`, `name="n" value="1"`}, nil)
}
