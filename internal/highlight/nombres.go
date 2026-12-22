package highlight

import (
	"path"
	"regexp"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
)

// Elección del lexer cuando el nombre de la extensión no basta: archivos que se reconocen por su nombre completo (Makefile,
// Dockerfile, go.mod, .env, .gitignore), por la línea `#!` del contenido, o que chroma confunde (`go.mod` es para él un archivo
// AMPL). El orden es: nombre especial, chroma por nombre, shebang, análisis del contenido.

// lexerPorNombre elige el lexer por el nombre del archivo, sin mirar el contenido. nil si no lo conoce.
func lexerPorNombre(name string) chroma.Lexer {
	base := strings.ToLower(path.Base(name))
	switch {
	case base == "go.mod" || base == "go.work" || base == "go.sum":
		return lexerGoMod
	case base == ".env" || strings.HasPrefix(base, ".env.") || strings.HasSuffix(base, ".env"):
		return lexerDotenv
	case strings.HasPrefix(base, ".") && strings.HasSuffix(base, "ignore"):
		return lexerIgnore
	case base == "dockerfile" || base == "containerfile" || strings.HasPrefix(base, "dockerfile.") || strings.HasSuffix(base, ".dockerfile"):
		return lexers.Get("docker")
	case base == "makefile" || base == "gnumakefile" || base == "bsdmakefile":
		return lexers.Get("makefile")
	}
	return porPatron(name)
}

// intérpretes de la línea `#!` y el lexer de chroma (por alias) que les corresponde.
var interpretes = map[string]string{
	"python": "python", "pypy": "python", "sh": "bash", "bash": "bash", "zsh": "bash", "ash": "bash", "dash": "bash", "ksh": "bash",
	"mksh": "bash", "fish": "fish", "node": "javascript", "nodejs": "javascript", "deno": "typescript", "bun": "javascript",
	"ts-node": "typescript", "tsx": "typescript", "ruby": "ruby", "jruby": "ruby", "perl": "perl", "php": "php", "lua": "lua",
	"luajit": "lua", "awk": "awk", "gawk": "awk", "mawk": "awk", "tclsh": "tcl", "wish": "tcl", "expect": "tcl", "rscript": "r",
	"pwsh": "powershell", "powershell": "powershell", "groovy": "groovy", "julia": "julia", "swift": "swift", "escript": "erlang",
	"elixir": "elixir", "make": "makefile", "osascript": "applescript",
}

var reVersionFinal = regexp.MustCompile(`[0-9.]+$`)

// interpreteDe devuelve el intérprete de una primera línea `#!/usr/bin/env -S python3 -u`, o "" si no es un shebang.
func interpreteDe(primera string) string {
	if !strings.HasPrefix(primera, "#!") {
		return ""
	}
	campos := strings.Fields(strings.TrimPrefix(primera, "#!"))
	if len(campos) == 0 {
		return ""
	}
	prog := path.Base(campos[0])
	if prog == "env" {
		prog = ""
		for _, c := range campos[1:] {
			if strings.HasPrefix(c, "-") || strings.Contains(c, "=") {
				continue // opciones de env (-S, -i) y variables (LANG=C)
			}
			prog = path.Base(c)
			break
		}
	}
	prog = strings.ToLower(prog)
	if n := strings.TrimRight(reVersionFinal.ReplaceAllString(prog, ""), "-"); n != "" {
		prog = n
	}
	return prog
}

// lexerPorShebang elige el lexer por el intérprete de la primera línea. nil si no hay shebang o no se conoce el intérprete.
func lexerPorShebang(texto string) chroma.Lexer {
	primera, _, _ := strings.Cut(texto, "\n")
	if len(primera) > 256 {
		primera = primera[:256]
	}
	alias, ok := interpretes[interpreteDe(strings.TrimRight(primera, "\r"))]
	if !ok {
		return nil
	}
	return lexers.Get(alias)
}

// etiquetas son los nombres de lenguaje de chroma que no se ven bien en una interfaz en español.
var etiquetas = map[string]string{
	"markdown": "Markdown", "plaintext": "Texto", "react": "JSX", "Bash": "Shell", "Docker": "Dockerfile", "Cheetah": "Plantilla",
	"vue": "Vue", "Makefile": "Makefile", "fallback": "Texto", "MySQL": "SQL",
}

// Etiqueta devuelve el nombre de un lenguaje de chroma como se muestra en jighub.
func Etiqueta(lexer string) string {
	if e, ok := etiquetas[lexer]; ok {
		return e
	}
	return lexer
}

// Lenguaje devuelve el nombre, tal como se muestra, del lenguaje de un archivo según su nombre. Vacío si no se conoce: el
// contenido (shebang) no se mira, para poder clasificar un árbol entero sin leer sus archivos.
func Lenguaje(name string) string {
	l := lexerPorNombre(name)
	if l == nil {
		return ""
	}
	return Etiqueta(l.Config().Name)
}

// ---------- lexers propios ----------

var lexerGoMod = chroma.MustNewLexer(&chroma.Config{Name: "Go Module"}, func() chroma.Rules {
	return chroma.Rules{"root": {
		{Pattern: `\s+`, Type: chroma.TextWhitespace},
		{Pattern: `//[^\n]*`, Type: chroma.CommentSingle},
		{Pattern: `(?:module|go|toolchain|godebug|require|replace|exclude|retract|use|tool|ignore)(?=[ \t]|$)`, Type: chroma.Keyword},
		{Pattern: `=>`, Type: chroma.Operator},
		{Pattern: `[()]`, Type: chroma.Punctuation},
		{Pattern: "\"[^\"\\n]*\"|`[^`\\n]*`", Type: chroma.LiteralString},
		{Pattern: `v\d[^\s]*`, Type: chroma.LiteralNumber},
		{Pattern: `h1:[A-Za-z0-9+/=]+`, Type: chroma.LiteralString},
		{Pattern: `\d+(?:\.\d+)*`, Type: chroma.LiteralNumber},
		{Pattern: "[^\\s()\"`]+", Type: chroma.Name},
	}}
})

var lexerDotenv = chroma.MustNewLexer(&chroma.Config{Name: "Dotenv"}, func() chroma.Rules {
	return chroma.Rules{
		"root": {
			{Pattern: `\s+`, Type: chroma.TextWhitespace},
			{Pattern: `#[^\n]*`, Type: chroma.CommentSingle},
			{Pattern: `(export)([ \t]+)`, Type: chroma.ByGroups(chroma.Keyword, chroma.TextWhitespace)},
			{Pattern: `([A-Za-z_][\w.\-]*)([ \t]*)(=)`, Type: chroma.ByGroups(chroma.NameVariable, chroma.TextWhitespace, chroma.Operator), Mutator: chroma.Push("valor")},
			{Pattern: `[^\n]+`, Type: chroma.Text},
		},
		"valor": {
			{Pattern: `\n`, Type: chroma.TextWhitespace, Mutator: chroma.Pop(1)},
			{Pattern: `[ \t]+#[^\n]*`, Type: chroma.CommentSingle},
			{Pattern: `[ \t]+`, Type: chroma.TextWhitespace},
			{Pattern: `"(?:\\.|[^"\\])*"`, Type: chroma.LiteralStringDouble},
			{Pattern: `'[^']*'`, Type: chroma.LiteralStringSingle},
			{Pattern: `\$\{[^}\n]*\}|\$[A-Za-z_]\w*`, Type: chroma.LiteralStringInterpol},
			{Pattern: `[^\s"'$]+`, Type: chroma.LiteralString},
			{Pattern: `.`, Type: chroma.LiteralString},
		},
	}
})

var lexerIgnore = chroma.MustNewLexer(&chroma.Config{Name: "Ignore"}, func() chroma.Rules {
	return chroma.Rules{"root": {
		{Pattern: `\s+`, Type: chroma.TextWhitespace},
		{Pattern: `^#[^\n]*`, Type: chroma.CommentSingle},
		{Pattern: `^!`, Type: chroma.Operator},
		{Pattern: `\*\*|\*|\?`, Type: chroma.Operator},
		{Pattern: `\[[^\]\n]*\]`, Type: chroma.LiteralStringEscape},
		{Pattern: `/`, Type: chroma.Punctuation},
		{Pattern: `[^\s*?\[/]+`, Type: chroma.Name},
		{Pattern: `.`, Type: chroma.Text},
	}}
})
