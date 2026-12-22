package highlight

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestLinesGo(t *testing.T) {
	src := []byte("package main\n\n// hola <b>\nfunc main() { x := \"a&b\" }\n")
	r := Lines(context.Background(), "main.go", src)
	if r.Lang != "Go" || r.Plain {
		t.Fatalf("lenguaje = %q plain=%v", r.Lang, r.Plain)
	}
	if len(r.Lines) != 4 {
		t.Fatalf("líneas = %d, quería 4: %q", len(r.Lines), r.Lines)
	}
	if !strings.Contains(r.Lines[0], `<span class="hl-kn">package</span>`) {
		t.Errorf("línea 1 sin palabra clave: %s", r.Lines[0])
	}
	if strings.Contains(r.Lines[2], "<b>") || !strings.Contains(r.Lines[2], "&lt;b&gt;") {
		t.Errorf("el comentario no escapó el HTML: %s", r.Lines[2])
	}
	if !strings.Contains(r.Lines[3], "a&amp;b") {
		t.Errorf("cadena sin escapar: %s", r.Lines[3])
	}
}

func TestMultilineTokenSplitsPerLine(t *testing.T) {
	r := Lines(context.Background(), "a.go", []byte("/* uno\ndos */\nvar x = 1"))
	if len(r.Lines) != 3 {
		t.Fatalf("líneas = %d: %q", len(r.Lines), r.Lines)
	}
	for i := 0; i < 2; i++ {
		if !strings.HasPrefix(r.Lines[i], `<span class="`) || !strings.HasSuffix(r.Lines[i], "</span>") {
			t.Errorf("línea %d: el comentario debe cerrarse en cada línea: %s", i+1, r.Lines[i])
		}
	}
}

func TestPlainWhenUnknownOrHuge(t *testing.T) {
	r := Lines(context.Background(), "LEEME.sin-tipo", []byte("<script>x</script>\nsegunda"))
	for _, l := range r.Lines {
		if strings.Contains(l, "<script>") {
			t.Fatalf("html sin escapar: %s", l)
		}
	}
	big := []byte(strings.Repeat("x := 1\n", MaxBytes/6))
	r = Lines(context.Background(), "big.go", big)
	if !r.Plain {
		t.Fatalf("un archivo de %d bytes debía salir sin resaltar", len(big))
	}
}

func TestCRLFAndEmpty(t *testing.T) {
	r := Lines(context.Background(), "a.txt", []byte("a\r\nb\r\n"))
	if len(r.Lines) != 2 {
		t.Fatalf("líneas = %q", r.Lines)
	}
	r = Lines(context.Background(), "vacio.go", nil)
	if len(r.Lines) != 1 || r.Lines[0] != "" {
		t.Fatalf("vacío = %q", r.Lines)
	}
}

func TestNombresEspecialesYShebang(t *testing.T) {
	casos := []struct {
		nombre, src, lang, clase string // clase: una clase que debe aparecer en el HTML
	}{
		{"Makefile", "build:\n\tgo build ./...\n", "Makefile", ""},
		{"Dockerfile", "FROM golang:1.22\nRUN go build\n", "Dockerfile", `class="hl-k`},
		{"dockerfile", "FROM scratch\n", "Dockerfile", ""},
		{"Dockerfile.prod", "FROM scratch\n", "Dockerfile", ""},
		{"go.mod", "module jighub\n\ngo 1.22\n\nrequire github.com/a/b v1.2.3 // indirect\n", "Go Module", `<span class="hl-k">module</span>`},
		{"go.work", "go 1.22\nuse ./a\n", "Go Module", ""},
		{"go.sum", "github.com/a/b v1.2.3 h1:abc=\n", "Go Module", ""},
		{".env", "# datos\nPORT=8080\nexport DB_URL=\"postgres://x\" # local\n", "Dotenv", `<span class="hl-c1"># datos</span>`},
		{".env.example", "KEY=${OTHER}\n", "Dotenv", ""},
		{".gitignore", "# nada\n/bin/\n*.test\n!keep.test\n", "Ignore", `<span class="hl-c1"># nada</span>`},
		{".dockerignore", "node_modules\n", "Ignore", ""},
		{"componente.templ", "package web\n\ntempl Hola() {\n\t<p>hola</p>\n}\n", "Templ", ""},
		{"servir", "#!/usr/bin/env python3\nprint('hola')\n", "Python", `<span class="hl-nb">print</span>`},
		{"correr", "#!/bin/sh\necho hola\n", "Shell", ""},
		{"paquete", "#!/usr/bin/env -S node --no-warnings\nconsole.log(1)\n", "JavaScript", ""},
		{"tarea", "#!/usr/bin/ruby2.7\nputs 1\n", "Ruby", ""},
		{"script.py", "#!/bin/bash\nx = 1\n", "Python", ""}, // el nombre manda sobre el shebang
	}
	for _, c := range casos {
		r := Lines(context.Background(), c.nombre, []byte(c.src))
		if r.Lang != c.lang || r.Plain {
			t.Errorf("%s: lenguaje %q (plain=%v), quería %q", c.nombre, r.Lang, r.Plain, c.lang)
			continue
		}
		if c.clase != "" && !strings.Contains(strings.Join(r.Lines, "\n"), c.clase) {
			t.Errorf("%s: falta %s en:\n%s", c.nombre, c.clase, strings.Join(r.Lines, "\n"))
		}
		if len(r.Lines) != strings.Count(strings.TrimSuffix(c.src, "\n"), "\n")+1 {
			t.Errorf("%s: %d líneas", c.nombre, len(r.Lines))
		}
	}
}

func TestEnvNoPartidaPorElValor(t *testing.T) {
	r := Lines(context.Background(), ".env", []byte("A=un valor con espacios\nB=\"dos\nlíneas\"\nC=\n"))
	if len(r.Lines) != 4 {
		t.Fatalf("líneas: %q", r.Lines)
	}
	if !strings.Contains(r.Lines[0], `class="hl-nv">A</span>`) {
		t.Errorf("la clave no es una variable: %s", r.Lines[0])
	}
}

func TestSinShebangNiNombreQuedaSinColor(t *testing.T) {
	r := Lines(context.Background(), "NOTAS", []byte("hola <b>\n"))
	if !r.Plain || strings.Contains(r.Lines[0], "<b>") {
		t.Errorf("NOTAS debería salir sin resaltar y escapado: %+v", r)
	}
	if got := interpreteDe("#!/usr/bin/env FOO=1 python3.11"); got != "python" {
		t.Errorf("intérprete = %q", got)
	}
	if got := interpreteDe("echo hola"); got != "" {
		t.Errorf("sin shebang = %q", got)
	}
}

func TestLenguajePorNombre(t *testing.T) {
	for nombre, quiero := range map[string]string{"a.go": "Go", "src/x.ts": "TypeScript", "go.mod": "Go Module", "README.md": "Markdown", "a.txt": "Texto", "a.sh": "Shell", "a.jsx": "JSX", "a.zzz": "", "LICENSE": ""} {
		if got := Lenguaje(nombre); got != quiero {
			t.Errorf("Lenguaje(%q) = %q, quería %q", nombre, got, quiero)
		}
	}
}

func TestLinkNamesWrapsKnownNamesOnly(t *testing.T) {
	r := Lines(context.Background(), "a.go", []byte("package a\n\nfunc Hola() { Otra(); x := 1 }\n"))
	names := NameTokens(r.Lines)
	have := map[string]bool{}
	for _, n := range names {
		have[n] = true
	}
	if !have["Hola"] || !have["Otra"] || have["func"] || have["package"] {
		t.Fatalf("nombres: %v", names)
	}
	out, n := LinkNames(r.Lines, map[string]bool{"Otra": true}, func(s string) string { return "/s?q=" + s + "&en=@1" })
	if n != 1 || strings.Count(strings.Join(out, ""), `class="sim"`) != 1 {
		t.Fatalf("enlaces: %d\n%s", n, strings.Join(out, "\n"))
	}
	if !strings.Contains(out[2], `<a class="sim" href="/s?q=Otra&amp;en=@1"><span class="`) || !strings.Contains(out[2], `Otra</span></a>`) {
		t.Errorf("marcado: %s", out[2])
	}
	// el original no se toca y sin coincidencias se devuelven las mismas líneas
	if strings.Contains(strings.Join(r.Lines, ""), "sim") {
		t.Error("LinkNames modificó la entrada")
	}
	if same, n := LinkNames(r.Lines, map[string]bool{"Nada": true}, func(string) string { return "" }); n != 0 || &same[0] != &r.Lines[0] {
		t.Error("sin coincidencias debe devolver las mismas líneas")
	}
}

func TestLinkNamesSkipsCommentsAndStrings(t *testing.T) {
	r := Lines(context.Background(), "a.go", []byte("package a\n\n// Hola es esto\nvar s = \"Hola\"\nvar Hola = 1\n"))
	out, n := LinkNames(r.Lines, map[string]bool{"Hola": true}, func(s string) string { return "/" + s })
	if n != 1 || !strings.Contains(out[4], `class="sim"`) || strings.Contains(out[2], "sim") || strings.Contains(out[3], "sim") {
		t.Fatalf("n=%d\n%s", n, strings.Join(out, "\n"))
	}
}

// Un archivo de 5000 líneas: marcar los nombres cuesta una fracción de lo que cuesta resaltarlo.
func big5000() []byte {
	var b strings.Builder
	b.WriteString("package a\n\n")
	for i := 0; b.Len() < 5000*38; i++ {
		b.WriteString("func Funcion(a int, b string) error { return helper(a, b) }\n")
	}
	return []byte(b.String())
}

func BenchmarkHighlight5000(b *testing.B) {
	src := big5000()
	for i := 0; i < b.N; i++ {
		Lines(context.Background(), "a.go", src)
	}
}

func BenchmarkLinkNames5000(b *testing.B) {
	r := Lines(context.Background(), "a.go", big5000())
	known := map[string]bool{"helper": true, "Funcion": true, "error": true}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		names := NameTokens(r.Lines)
		LinkNames(r.Lines, known, func(s string) string { return "/org/proj/simbolos?q=" + s + "&en=@123" })
		_ = names
	}
}

func TestLinesLangByName(t *testing.T) {
	r := LinesLang(context.Background(), "python", []byte("import os\nprint(1)"))
	if len(r.Lines) != 2 || r.Plain || !strings.Contains(r.Lines[0], `<span class="hl-kn">import</span>`) {
		t.Errorf("python: %+v", r)
	}
	if r := LinesLang(context.Background(), "lenguaje-que-no-existe", []byte("a < b")); !r.Plain || r.Lines[0] != "a &lt; b" {
		t.Errorf("desconocido: %+v", r)
	}
	if r := LinesLang(context.Background(), "", []byte("x")); !r.Plain {
		t.Errorf("sin lenguaje: %+v", r)
	}
}

// Ataque: entradas que hacen retroceder a las expresiones regulares de los lexers, o lexers sin fin de reglas que probar.
func TestHighlightAttackEnds(t *testing.T) {
	inputs := []string{
		strings.Repeat("\"", 200_000),
		strings.Repeat("(", 200_000),
		strings.Repeat("/*", 100_000),
		strings.Repeat("a ", 100_000) + "\"",
		strings.Repeat("<a ", 100_000),
	}
	for _, name := range []string{"x.js", "x.py", "x.rb", "x.html", "x.md", "x.pl", "x.yaml", "x.php"} {
		for i, in := range inputs {
			start := time.Now()
			r := Lines(context.Background(), name, []byte(in))
			// Un segundo de resaltado más la espera de un hueco que otro caso aún no soltó.
			if d := time.Since(start); d > 4*time.Second {
				t.Fatalf("%s caso %d: tardó %s", name, i, d)
			}
			if len(r.Lines) != 1 {
				t.Fatalf("%s caso %d: %d líneas", name, i, len(r.Lines))
			}
		}
	}
}

// Una expresión regular se ve: su clase no puede ser «sr», que en la hoja de estilos oculta el texto.
func TestRegexIsNotHidden(t *testing.T) {
	out := strings.Join(ByLanguage("js", []byte("const r = /ejecuta esto/g;\n")).Lines, "\n")
	if strings.Contains(out, `class="sr"`) || !strings.Contains(out, "ejecuta esto") {
		t.Fatal(out)
	}
}
