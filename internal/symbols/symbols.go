// Package symbols extrae las definiciones de un archivo de código (funciones, métodos, tipos, constantes…) para ir a la
// definición y buscar símbolos. Go se analiza con go/parser; los demás lenguajes con extractores por líneas sobre el texto
// con los comentarios y las cadenas ya enmascarados (mask.go). No usa red ni base de datos: es una función del texto.
package symbols

import (
	"context"
	"path"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"jighub/internal/ajeno"
	"jighub/internal/claves"
)

// MaxBytes es el tope de tamaño de un archivo para indexarlo; más grande se salta.
const MaxBytes = 1 << 20

// SkipCut marca un archivo indexado solo en parte: tiene más símbolos o más nombres distintos de los que se guardan.
const SkipCut = "recortado"

// Tipos de símbolo (los valores que se guardan; la interfaz los traduce).
const (
	KindFunc      = "func"
	KindMethod    = "method"
	KindType      = "type"
	KindStruct    = "struct"
	KindInterface = "interface"
	KindClass     = "class"
	KindEnum      = "enum"
	KindTrait     = "trait"
	KindConst     = "const"
	KindVar       = "var"
	KindModule    = "module"
	KindMacro     = "macro"
	KindTempl     = "templ"
)

// Kinds lista los tipos de símbolo, en el orden en que se ofrecen como filtro.
var Kinds = []string{KindFunc, KindMethod, KindClass, KindStruct, KindInterface, KindTrait, KindEnum, KindType, KindConst, KindVar, KindModule, KindMacro, KindTempl}

// ValidName acepta un identificador de programa: lo que se puede preguntar como nombre de un símbolo.
func ValidName(s string) bool {
	if s == "" || len(s) > 120 || !utf8.ValidString(s) {
		return false
	}
	for i, r := range s {
		switch {
		case r == '_' || r == '$' || r == '~' || unicode.IsLetter(r):
		case i > 0 && (unicode.IsDigit(r) || r == '?' || r == '!'):
		default:
			return false
		}
	}
	return true
}

// Symbol es una definición. Line y Col empiezan en 1 (Col cuenta caracteres, no bytes).
type Symbol struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Line  int    `json:"line"`
	Col   int    `json:"col"`
	Scope string `json:"scope,omitempty"` // receptor, clase o módulo que lo contiene
	Sig   string `json:"sig,omitempty"`   // primera línea de la declaración, sin cuerpo
}

// Ident es una aparición de un identificador fuera de comentarios y cadenas.
type Ident struct {
	Name string
	Line int
	Col  int
}

// Lenguajes que se entienden.
const (
	Go         = "go"
	Python     = "python"
	JavaScript = "javascript"
	TypeScript = "typescript"
	Rust       = "rust"
	C          = "c"
	Cpp        = "cpp"
	Java       = "java"
	CSharp     = "csharp"
	Ruby       = "ruby"
	PHP        = "php"
	Shell      = "shell"
	Kotlin     = "kotlin"
	Swift      = "swift"
	Templ      = "templ"
)

// Langs lista los lenguajes en orden alfabético de su nombre visible.
var Langs = []string{C, CSharp, Cpp, Go, Java, JavaScript, Kotlin, PHP, Python, Ruby, Rust, Shell, Swift, Templ, TypeScript}

var byExt = map[string]string{
	".go": Go, ".py": Python, ".pyi": Python,
	".js": JavaScript, ".mjs": JavaScript, ".cjs": JavaScript, ".jsx": JavaScript,
	".ts": TypeScript, ".tsx": TypeScript, ".mts": TypeScript, ".cts": TypeScript,
	".rs": Rust, ".c": C, ".h": C,
	".cc": Cpp, ".cpp": Cpp, ".cxx": Cpp, ".hpp": Cpp, ".hh": Cpp, ".hxx": Cpp,
	".java": Java, ".cs": CSharp, ".rb": Ruby, ".php": PHP,
	".sh": Shell, ".bash": Shell, ".zsh": Shell,
	".kt": Kotlin, ".kts": Kotlin, ".swift": Swift, ".templ": Templ,
}

// LangOf devuelve el lenguaje de un archivo según su extensión, o "" si no se entiende.
func LangOf(p string) string { return byExt[strings.ToLower(path.Ext(p))] }

// Extensions son las extensiones que se indexan (en minúsculas, con el punto).
func Extensions() []string {
	out := make([]string, 0, len(byExt))
	for e := range byExt {
		out = append(out, e)
	}
	sort.Strings(out)
	return out
}

// LangLabel es el nombre visible de un lenguaje.
func LangLabel(l string) string {
	switch l {
	case Cpp:
		return "C++"
	case CSharp:
		return "C#"
	case PHP:
		return "PHP"
	case JavaScript:
		return "JavaScript"
	case TypeScript:
		return "TypeScript"
	case Templ:
		return "templ"
	}
	if l == "" {
		return ""
	}
	return strings.ToUpper(l[:1]) + l[1:]
}

// depDirs son las carpetas de dependencias y de lo compilado: lo de dentro no se indexa.
var depDirs = []string{"node_modules", "vendor", "dist"}

func depDir(name string) bool { return slices.Contains(depDirs, strings.ToLower(name)) }

// Skip dice por qué un archivo no se indexa ("" si sí): demasiado grande, minificado, gemelo generado de otra fuente o de dependencias.
func Skip(p string, src []byte) string {
	if len(src) > MaxBytes {
		return "grande"
	}
	if !utf8.Valid(src) {
		return "binario"
	}
	l := strings.ToLower(p)
	// El código generado sí se indexa (sqlc, protobuf…: es adonde lleva «ir a la definición»), salvo el gemelo de una fuente que ya se
	// indexa (`*_templ.go` sale de un `.templ`), las dependencias, lo compilado y los minificados.
	for _, suf := range []string{"_templ.go", ".min.js", ".min.mjs", ".d.ts"} {
		if strings.HasSuffix(l, suf) {
			return "generado"
		}
	}
	if dirs := strings.Split(l, "/"); slices.ContainsFunc(dirs[:len(dirs)-1], depDir) {
		return "generado"
	}
	if minified(src) {
		return "minificado"
	}
	return ""
}

// minified detecta código en pocas líneas muy largas.
func minified(src []byte) bool {
	if len(src) < 2000 {
		return false
	}
	lines := 1
	longest, cur := 0, 0
	for _, c := range src {
		if c == '\n' {
			lines++
			longest = max(longest, cur)
			cur = 0
		} else {
			cur++
		}
	}
	longest = max(longest, cur)
	return longest > 1500 || len(src)/lines > 300
}

// Extract devuelve las definiciones de un archivo del lenguaje dado, ordenadas por posición.
func Extract(lang string, src []byte) []Symbol {
	out, _ := extractChecked(lang, src)
	return out
}

func extractChecked(lang string, src []byte) ([]Symbol, error) {
	return ajeno.Analizar(context.Background(), "symbols.extract", len(src), ajeno.Tope, ajeno.Plazo, func() ([]Symbol, error) { return extractHere(lang, src), nil })
}

func extractHere(lang string, src []byte) []Symbol {
	text := strings.ReplaceAll(string(src), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	var out []Symbol
	switch lang {
	case Go:
		out = extractGo(text)
	case Python:
		out = extractPython(text)
	case Ruby:
		out = extractRuby(text)
	case Templ:
		out = extractBrace(text, templLang)
	default:
		if l, ok := braceLangs[lang]; ok {
			out = extractBrace(text, l)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Line != out[j].Line {
			return out[i].Line < out[j].Line
		}
		return out[i].Col < out[j].Col
	})
	return out
}

// shortSig deja la primera línea de una declaración en una firma corta: sin sangría, sin la llave que abre el cuerpo ni
// los dos puntos finales, con los espacios repetidos reducidos y cortada a 140 caracteres. Las claves van tapadas, y se tapan
// antes de cortar: partida por el recorte, una clave no se reconocería.
func shortSig(line string) string {
	s := strings.Join(strings.Fields(strings.ReplaceAll(line, "\x00", "")), " ") // PostgreSQL no guarda NUL y la versión no entraba al índice
	s = claves.Redact(s)
	s = strings.TrimSpace(strings.TrimSuffix(s, "{"))
	s = strings.TrimSpace(strings.TrimSuffix(s, ":"))
	if utf8.RuneCountInString(s) > 140 {
		r := []rune(s)
		s = string(r[:139]) + "…"
	}
	return s
}

// runeCol convierte un desplazamiento en bytes dentro de una línea en una columna de caracteres que empieza en 1.
func runeCol(line string, byteOff int) int {
	if byteOff > len(line) {
		byteOff = len(line)
	}
	return utf8.RuneCountInString(line[:byteOff]) + 1
}
