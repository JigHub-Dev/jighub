package symbols

// Las importaciones de un archivo, para saber de qué paquetes trae cosas sin volver a leerlo (docs/diseno/SIMBOLOS.md). Se
// guardan con las palabras del archivo, como claves que ningún identificador puede ser (llevan `@`), así que las sirve el mismo
// índice invertido. Solo Go (y templ), JavaScript/TypeScript y Python: en ellos nada de otro paquete se usa sin importarlo. internal/usos
// reconoce las importaciones con estas mismas expresiones, así que la lista nunca se queda corta.

import (
	"go/parser"
	"go/token"
	"regexp"
	"strconv"
	"strings"
)

// ImportsKnown marca un archivo cuyas importaciones están todas guardadas: si no tiene la clave de un paquete, no lo importa.
const ImportsKnown = "@imports"

// Topes: con más, no se marca el archivo como completo.
const (
	maxImportKeys    = 500
	maxImportMatches = 500
)

// Cómo se reconoce una importación en JavaScript y en Python.
var (
	JSImportRE   = regexp.MustCompile(`\bimport\s+(?:type\s+)?([^'";()]*?)\s*\bfrom\s*["']([^"'\n]+)["']`)
	JSExportRE   = regexp.MustCompile(`\bexport\s+(?:type\s+)?(\*(?:\s+as\s+[\w$]+)?|\{[^}]*\})\s*from\s*["']([^"'\n]+)["']`)
	JSRequireRE  = regexp.MustCompile(`\b(?:const|let|var)\s+(\{[^}]*\}|[A-Za-z_$][\w$]*)\s*=\s*(?:await\s+)?(?:require|import)\s*\(\s*["']([^"'\n]+)["']\s*\)`)
	PyFromRE     = regexp.MustCompile(`(?m)^[ \t]*from[ \t]+([\w.]+)[ \t]+import[ \t]+(\([^)]*\)|[^\n;#]+)`)
	PyImportRE   = regexp.MustCompile(`(?m)^[ \t]*import[ \t]+([^\n;#]+)`)
	pyImportName = regexp.MustCompile(`^[ \t(]*([A-Za-z_]\w*)`)
)

// ImportKey es la clave de un paquete en el índice, según el lenguaje ("" si de ese lenguaje no se guardan): en Go la ruta de
// importación, en JavaScript el nombre del paquete y en Python el paquete raíz.
func ImportKey(lang, pkg string) string {
	switch lang {
	case Go, Templ:
		return "@go:" + pkg
	case JavaScript, TypeScript:
		parts := strings.SplitN(pkg, "/", 3)
		if strings.HasPrefix(pkg, "@") && len(parts) > 1 {
			return "@js:" + parts[0] + "/" + parts[1]
		}
		return "@js:" + parts[0]
	case Python:
		top, _, _ := strings.Cut(pkg, ".")
		return "@py:" + top
	}
	return ""
}

// importKeys son las claves de lo que importa un archivo, con ImportsKnown si están todas; nil si de su lenguaje no se guardan o
// no se pudo leer.
func importKeys(lang string, src []byte) []string {
	seen := map[string]bool{}
	var out []string
	complete := true
	add := func(spec string) {
		if spec == "" {
			return
		}
		if len(spec) > 300 || strings.ContainsRune(spec, 0) { // no se guarda, así que la lista no está entera
			complete = false
			return
		}
		k := ImportKey(lang, spec)
		switch {
		case seen[k]:
		case len(out) >= maxImportKeys:
			complete = false
		default:
			seen[k] = true
			out = append(out, k)
		}
	}
	switch lang {
	case Go, Templ: // la cabecera de un .templ es Go, y con ImportsOnly no se pasa de ella
		f, err := parser.ParseFile(token.NewFileSet(), "x.go", src, parser.ImportsOnly)
		if err != nil || f == nil {
			return nil
		}
		for _, im := range f.Imports {
			spec, _ := strconv.Unquote(im.Path.Value)
			add(spec)
		}
	case JavaScript, TypeScript:
		text := normalize(src)
		for _, re := range []*regexp.Regexp{JSImportRE, JSExportRE, JSRequireRE} {
			found := re.FindAllStringSubmatch(text, maxImportMatches)
			complete = complete && len(found) < maxImportMatches
			for _, m := range found {
				if !strings.HasPrefix(m[2], ".") && !strings.HasPrefix(m[2], "/") {
					add(m[2])
				}
			}
		}
	case Python:
		text := mask(normalize(src), maskPython)
		froms := PyFromRE.FindAllStringSubmatch(text, maxImportMatches)
		plain := PyImportRE.FindAllStringSubmatch(text, maxImportMatches)
		complete = len(froms) < maxImportMatches && len(plain) < maxImportMatches
		for _, m := range froms {
			if !strings.HasPrefix(m[1], ".") {
				add(m[1])
			}
		}
		for _, m := range plain {
			for part := range strings.SplitSeq(m[1], ",") {
				if n := pyImportName.FindStringSubmatch(part); n != nil {
					add(n[1])
				}
			}
		}
	default:
		return nil
	}
	if complete {
		out = append(out, ImportsKnown)
	}
	return out
}
