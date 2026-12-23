package usos

// Los .templ son Go con plantillas: la cabecera (package e import) es Go y se lee con su analizador; el resto se mira como texto
// sin comentarios ni cadenas. Lo que no está donde templ espera código queda en «posible» (docs/diseno/SIMBOLOS.md).

import (
	"go/parser"
	"go/token"
	"path"
	"strconv"
	"strings"
)

func isTempl(file string) bool { return strings.HasSuffix(file, ".templ") }

// templMask blanquea comentarios y el interior de las cadenas de comillas dobles, sin mover nada de sitio. `//` solo comenta al
// principio de la línea (en el texto HTML hay direcciones) y los apóstrofos no abren nada.
func templMask(src string) string {
	out := []byte(src)
	blank := func(from, to int) {
		for i := from; i < to; i++ {
			if out[i] != '\n' {
				out[i] = ' '
			}
		}
	}
	open := map[string]bool{"/*": true, "<!--": true} // los que aún pueden encontrar cierre: así el recorrido es lineal
	lineStart := true
	for i := 0; i < len(src); {
		c := src[i]
		if lineStart && strings.HasPrefix(src[i:], "//") {
			end := strings.IndexByte(src[i:], '\n')
			if end < 0 {
				end = len(src) - i
			}
			blank(i, i+end)
			i += end
			continue
		}
		lineStart = c == '\n' || lineStart && (c == ' ' || c == '\t')
		skipped := false
		for _, m := range [2][2]string{{"/*", "*/"}, {"<!--", "-->"}} {
			if !open[m[0]] || !strings.HasPrefix(src[i:], m[0]) {
				continue
			}
			end := strings.Index(src[i+len(m[0]):], m[1])
			if end < 0 {
				open[m[0]] = false
				continue
			}
			to := i + len(m[0]) + end + len(m[1])
			blank(i, to)
			i, skipped = to, true
			break
		}
		switch {
		case skipped:
		case c == '"':
			j := i + 1
			for j < len(src) && src[j] != '"' && src[j] != '\n' {
				if src[j] == '\\' && j+1 < len(src) && src[j+1] != '\n' {
					j++
				}
				j++
			}
			if j < len(src) && src[j] == '"' {
				blank(i+1, j)
				j++
			}
			i = j
		default:
			i++
		}
	}
	return string(out)
}

// maxTemplHead es cuánto de la línea, hacia atrás, se mira para saber si ahí va código.
const maxTemplHead = 400

// templCode dice si en masked, en off, templ espera código Go: tras `@`, dentro de llaves o en una línea de Go.
func templCode(masked string, off, end int) bool {
	from := max(0, off-maxTemplHead)
	if i := strings.LastIndexByte(masked[from:off], '\n'); i >= 0 {
		from += i + 1
	}
	head := masked[from:off]
	if t := strings.TrimRight(head, " \t"); t != "" && strings.IndexByte("@({=,*]&!", t[len(t)-1]) >= 0 {
		return true
	}
	if strings.Count(head, "{") > strings.Count(head, "}") {
		return true
	}
	t := strings.TrimLeft(head, " \t")
	if t == "" {
		return strings.HasPrefix(masked[end:], "(") // una llamada sola en su línea
	}
	for _, kw := range []string{"if ", "for ", "switch ", "case ", "return ", "var ", "func ", "else if ", "templ "} {
		if strings.HasPrefix(t, kw) {
			return true
		}
	}
	return false
}

// templUses es goUses para un .templ: mismas certezas, leyendo las importaciones de la cabecera.
func templUses(o *Origin, mod goMod, src string) (File, bool) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, parser.ImportsOnly)
	if f == nil || err != nil {
		return File{}, false
	}
	res := newFound(src)
	aliases, dot := []string{}, false
	for _, im := range f.Imports {
		if spec, _ := strconv.Unquote(im.Path.Value); spec != o.Package {
			continue
		}
		local := o.goName
		if im.Name != nil {
			local = im.Name.Name
		}
		res.imported(fset.PositionFor(im.Pos(), false).Line)
		switch local {
		case "_":
		case ".":
			dot = true
		default:
			aliases = append(aliases, local)
		}
	}
	if len(res.imports) == 0 {
		return File{}, false
	}
	masked := templMask(src)
	if o.Member {
		res.maybe = append(res.maybe, members(masked, o.Name, nil)...)
		res.doubt("es un método: sin analizar tipos no se sabe sobre qué valor se llama")
		return goResult(res, o, mod)
	}
	var loose []int
	at := lineCounter(masked)
	for _, alias := range aliases[:min(len(aliases), 4)] {
		full := alias + "." + o.Name
		eachWord(masked, full, func(off int) {
			switch {
			case before(masked, off) == '.':
			case templCode(masked, off, off+len(full)):
				res.sure = append(res.sure, at(off))
			default:
				loose = append(loose, at(off))
			}
		})
	}
	// Lo que solo sale en el texto no es un uso si ya hay otros en el código; si es lo único, se enseña como dudoso.
	if len(res.sure) == 0 && len(loose) > 0 {
		res.doubt("en una plantilla no consta que esa línea sea código")
		res.maybe = append(res.maybe, loose...)
	}
	if dot {
		for _, line := range bare(masked, o.Name, nil) {
			res.doubt("lo importa con punto: el nombre suelto puede ser de otra cosa")
			res.maybe = append(res.maybe, line)
		}
	}
	return goResult(res, o, mod)
}

// templExternal es goExternal para un .templ: lo que se escribe detrás de un paquete de fuera.
func templExternal(raw string, add func(string)) {
	f, err := parser.ParseFile(token.NewFileSet(), "x.go", raw, parser.ImportsOnly)
	if f == nil || err != nil {
		return
	}
	masked := templMask(raw)
	seen := map[string]bool{}
	for _, im := range f.Imports {
		spec, _ := strconv.Unquote(im.Path.Value)
		if first, _, _ := strings.Cut(spec, "/"); spec == "" || goStd[first] {
			continue
		}
		local := goLocal(spec)
		if local == "" {
			local = path.Base(spec)
		}
		if im.Name != nil {
			local = im.Name.Name
		}
		if local != "_" && local != "." && !seen[local] && len(seen) < 100 {
			seen[local] = true
			memberNames(masked, local, ".", add)
		}
	}
}
