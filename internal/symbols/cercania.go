package symbols

// Con varias definiciones de un nombre, las importaciones del archivo que se mira dicen cuál es más probable
// (docs/diseno/SIMBOLOS.md). Solo cambia el orden: no se quita ninguna ni se afirma cuál es.

import (
	"context"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/store"
)

// maxFromImports acota las importaciones que se miran del archivo de quien pregunta.
const maxFromImports = 300

var jvmFromRE = regexp.MustCompile(`(?m)^[ \t]*import[ \t]+(?:static[ \t]+)?([A-Za-z_]\w*(?:\.\w+)*)(\.\*)?`)

// fromImport es algo que trae el archivo: target es una ruta sin extensión (o una carpeta, si dir), names lo que nombra de ahí.
type fromImport struct {
	target string
	names  map[string]bool
	dir    bool // trae lo que haya en esa carpeta
	suffix bool // la ruta del repositorio puede tener carpetas por delante
}

// fromImports lee lo que importa el archivo from, con contenido src.
func fromImports(from string, src []byte) []fromImport {
	lang, dir := LangOf(from), path.Dir(from)
	var out []fromImport
	add := func(i fromImport) {
		if len(out) < maxFromImports && i.target != "" && i.target != "." {
			out = append(out, i)
		}
	}
	switch lang {
	case Go, Templ:
		f, err := parser.ParseFile(token.NewFileSet(), "x.go", src, parser.ImportsOnly)
		if f == nil || err != nil {
			return nil
		}
		for _, im := range f.Imports {
			spec, _ := strconv.Unquote(im.Path.Value)
			add(fromImport{target: spec, dir: true})
		}
	case JavaScript, TypeScript:
		text := normalize(src)
		for _, re := range []*regexp.Regexp{JSImportRE, JSExportRE, JSRequireRE} {
			for _, m := range re.FindAllStringSubmatch(text, maxFromImports) {
				if strings.HasPrefix(m[2], ".") {
					add(fromImport{target: jsStem(path.Join(dir, m[2])), names: importedNames(m[1])})
				}
			}
		}
	case Python:
		text := mask(normalize(src), maskPython)
		module := func(spec string) (target string, suffix bool) {
			rest := strings.TrimLeft(spec, ".")
			dots := len(spec) - len(rest)
			rest = strings.ReplaceAll(rest, ".", "/")
			if dots == 0 {
				return rest, true
			}
			base := dir
			for range min(dots, 20) - 1 {
				base = path.Dir(base)
			}
			return path.Join(base, rest), false
		}
		for _, m := range PyFromRE.FindAllStringSubmatch(text, maxFromImports) {
			target, suffix := module(m[1])
			add(fromImport{target: target, names: importedNames(m[2]), suffix: suffix})
		}
		for _, m := range PyImportRE.FindAllStringSubmatch(text, maxFromImports) {
			for part := range strings.SplitSeq(m[1], ",") {
				if n := strings.Fields(part); len(n) > 0 {
					target, suffix := module(n[0])
					add(fromImport{target: target, suffix: suffix})
				}
			}
		}
	case Java, Kotlin:
		text := normalize(src)
		for _, m := range jvmFromRE.FindAllStringSubmatch(text, maxFromImports) {
			target := strings.ReplaceAll(m[1], ".", "/")
			if m[2] != "" {
				add(fromImport{target: target, dir: true, suffix: true})
				continue
			}
			add(fromImport{target: target, names: importedNames(path.Base(target)), suffix: true})
		}
	}
	return out
}

// stem es la ruta sin extensión.
func stem(p string) string { return strings.TrimSuffix(p, path.Ext(p)) }

// jsStem quita solo la extensión de JavaScript o TypeScript: en `./usuario.service` el punto es del nombre.
func jsStem(p string) string {
	switch path.Ext(p) {
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts":
		return stem(p)
	}
	return p
}

// maxImportedNames son las palabras que se miran de lo que nombra una importación.
const maxImportedNames = 1000

// importedNames son las palabras de una lista de importación. Se parten una vez: la lista puede ser todo el archivo y se
// pregunta por cada definición.
func importedNames(list string) map[string]bool {
	out := map[string]bool{}
	for word := range strings.FieldsFuncSeq(list, func(r rune) bool {
		return r != '_' && r != '$' && !(r >= '0' && r <= '9') && !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') && r < 0x80
	}) {
		if len(out) >= maxImportedNames {
			break
		}
		out[word] = true
	}
	return out
}

// broughtBy dice cuánto apunta lo importado a d: 0, se importa ese nombre de su archivo; 1, se importa su módulo o paquete; 2, nada.
func broughtBy(imports []fromImport, d Def) int {
	file := stem(d.Path)
	best := 2
	is := func(have string, i fromImport) bool {
		return have == i.target || i.suffix && strings.HasSuffix(have, "/"+i.target)
	}
	for _, i := range imports {
		switch {
		case i.dir && (d.Lang == Go || d.Lang == Templ):
			// La ruta de importación lleva delante el módulo: su final es la carpeta.
			if in := path.Dir(d.Path); in != "." && (i.target == in || strings.HasSuffix(i.target, "/"+in)) {
				best = min(best, 1)
			}
		case i.dir:
			if is(path.Dir(d.Path), i) {
				best = min(best, 1)
			}
		case is(file, i), is(file, fromImport{target: i.target + "/index", suffix: i.suffix}), is(file, fromImport{target: i.target + "/__init__", suffix: i.suffix}):
			if i.names[d.Name] {
				return 0
			}
			best = min(best, 1)
		}
	}
	return best
}

// rankImports es Rank sabiendo qué importa from: tras el propio archivo va lo que se importa por su nombre, luego la misma
// carpeta, luego los módulos importados y el resto como en Rank.
func rankImports(defs []Def, from string, imports []fromImport) {
	lang, dir := family(LangOf(from)), path.Dir(from)
	rate := func(d Def) int {
		same := family(d.Lang) == lang
		brought := 2
		if same {
			brought = broughtBy(imports, d)
		}
		switch {
		case d.Path == from:
			return 0
		case brought == 0:
			return 1
		case same && path.Dir(d.Path) == dir:
			return 2
		case brought == 1:
			return 3
		case same:
			return 4
		}
		return 5
	}
	// Una vez por definición, no en cada comparación al ordenar: cada una recorre todas las importaciones.
	type rated struct {
		d     Def
		score int
	}
	list := make([]rated, len(defs))
	for i, d := range defs {
		list[i] = rated{d, rate(d)}
	}
	slices.SortStableFunc(list, func(a, b rated) int { return a.score - b.score })
	for i, r := range list {
		defs[i] = r.d
	}
}

// RankFrom ordena las candidatas como Rank y lee el archivo from en @tx para poner delante lo que importa y, con la línea en que
// está el nombre (line; 0 si no se sabe), las del tipo del valor sobre el que se llama. Devuelve ese tipo si marcó alguna. Si el
// archivo no se puede leer, queda el orden de Rank.
func (s *Service) RankFrom(ctx context.Context, p store.Project, tx uint64, defs []Def, from string, line int) (Receiver, bool) {
	Rank(defs, from)
	if from == "" || len(defs) == 0 || len(defs) < 2 && line < 1 || s.JD == nil {
		return Receiver{}, false
	}
	data, _, err := s.JD.ReadFile(ctx, p.JigdProject, tx, from, MaxBytes)
	if err != nil {
		return Receiver{}, false
	}
	if len(defs) > 1 {
		imports := fromImports(from, data)
		if s.JD != nil {
			var failed error // sin el tsconfig queda el orden de las relativas
			t := s.tree(ctx, p, tx, newTreeSeen(), &failed)
			imports = append(imports, aliasImports(from, data, t.Stat, t.Read)...)
		}
		if len(imports) > 0 {
			rankImports(defs, from, imports)
		}
	}
	if line < 1 {
		return Receiver{}, false
	}
	r, ok := ReceiverAt(LangOf(from), data, line, defs[0].Name)
	if !ok || !MarkReceiver(defs, from, r) {
		return Receiver{}, false
	}
	return r, true
}
