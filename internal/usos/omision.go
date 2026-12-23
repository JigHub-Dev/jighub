package usos

import (
	"context"
	"path"
	"regexp"
	"slices"
	"strings"

	"jighub/internal/store"
	"jighub/internal/symbols"
)

// Una importación por omisión pone el nombre que quiere: `import Boton from '@acme/ui'` puede ser la clase Button. Para «ir a la
// definición» se lee en el paquete que publica esa ruta qué exporta por omisión, y se busca también por ese nombre. Que de verdad
// sea ese lo decide después el analizador de usos, como con cualquier otro nombre.

const (
	omisionReads = 4         // archivos de entrada que se leen de un proyecto
	omisionBytes = 256 << 10 // tamaño de cada uno
)

var (
	jsDefaultDeclRE = regexp.MustCompile(`(?m)^[ \t]*export[ \t]+default[ \t]+(?:async[ \t]+)?(?:abstract[ \t]+)?(?:class|function)[ \t]*\*?[ \t]*([A-Za-z_$][\w$]*)`)
	jsDefaultNameRE = regexp.MustCompile(`(?m)^[ \t]*(?:export[ \t]+default|module\.exports[ \t]*=)[ \t]+([A-Za-z_$][\w$]*)[ \t]*;?[ \t\r]*$`)
	jsDefaultAsRE   = regexp.MustCompile(`(?m)^[ \t]*export[ \t]*\{[^}]*?\b([A-Za-z_$][\w$]*)[ \t]+as[ \t]+default\b`)
	jsDefaultFromRE = regexp.MustCompile(`(?m)^[ \t]*export[ \t]*\{[ \t]*default(?:[ \t]+as[ \t]+default)?[ \t]*\}[ \t]*from[ \t]*['"](\.[^'"\n]{0,200})['"]`)
)

// defaultImports son las rutas de paquete de las que file trae name como importación por omisión.
func defaultImports(file, raw, name string) []string {
	src := symbols.Normalize([]byte(raw))
	var out []string
	for _, s := range jsStatements(src, symbols.Mask(symbols.LangOf(file), src)) {
		if def, _, _ := jsClause(s.clause); def == name && jsOutside(s.spec) && !slices.Contains(out, s.spec) && len(out) < 4 {
			out = append(out, s.spec)
		}
	}
	return out
}

// defaultExport dice qué nombre exporta por omisión el texto de file, o de qué archivo de al lado lo reexporta.
func defaultExport(file, raw string) (name, from string) {
	src := symbols.Normalize([]byte(raw))
	masked := symbols.Mask(symbols.LangOf(file), src)
	first := func(re *regexp.Regexp) string {
		for _, m := range re.FindAllStringSubmatchIndex(src, 20) {
			at := m[0] + len(src[m[0]:m[1]]) - len(strings.TrimLeft(src[m[0]:m[1]], " \t\r\n"))
			if masked[at] == src[at] { // no vale dentro de un comentario o de una cadena
				return src[m[2]:m[3]]
			}
		}
		return ""
	}
	for _, re := range []*regexp.Regexp{jsDefaultDeclRE, jsDefaultAsRE, jsDefaultNameRE} {
		if n := first(re); n != "" && n != "class" && n != "function" && n != "async" {
			return n, ""
		}
	}
	return "", first(jsDefaultFromRE)
}

// entryCandidates son los archivos donde puede estar lo que responde a spec en el paquete pkg.
func entryCandidates(pkg jsPkg, spec string) []string {
	sub, ok := strings.CutPrefix(spec, pkg.Name)
	if !ok || pkg.Name == "" || sub != "" && !strings.HasPrefix(sub, "/") {
		return nil
	}
	var stems []string
	if sub = strings.Trim(sub, "/"); sub == "" {
		stems = append(append(stems, pkg.Entries...), "src/index", "index")
	} else {
		stems = []string{sub, sub + "/index", "src/" + sub, "src/" + sub + "/index"}
	}
	var out []string
	for _, st := range stems {
		at := path.Join(path.Dir(pkg.Path), st)
		if at != ".." && !strings.HasPrefix(at, "../") {
			out = append(out, moduleFiles(at)...)
		}
	}
	return out
}

func moduleFiles(stem string) []string {
	stem = trimJSExt(stem)
	return []string{stem + ".ts", stem + ".tsx", stem + ".js", stem + ".jsx", stem + ".mjs"}
}

// defaultExports son los nombres que el proyecto p exporta por omisión desde las rutas de specs. Lo que no se lee no cuenta.
func (s Search) defaultExports(ctx context.Context, p store.Project, specs []string, reads *int) []string {
	manifests, _, err := s.manifests(ctx, p, famJS)
	if err != nil {
		return nil
	}
	var want []string
	for _, pkg := range jsPkgs(manifests) {
		for _, spec := range specs {
			want = append(want, entryCandidates(pkg, spec)...)
		}
	}
	var out []string
	left := omisionReads
	for hop := 0; hop < 2 && len(want) > 0; hop++ {
		list, err := s.versions(ctx, `SELECT path, tx FROM path_current WHERE project_id = $1 AND live AND path = ANY($2::text[]) LIMIT $3`,
			p.ID, want[:min(len(want), 200)], omisionReads)
		if err != nil {
			return out
		}
		want = nil
		for _, v := range list {
			if left <= 0 || *reads >= maxReads || ctx.Err() != nil {
				return out
			}
			left--
			*reads++
			data, _, err := s.JD.ReadFile(ctx, p.JigdProject, uint64(v.tx), v.path, omisionBytes)
			if err != nil {
				continue
			}
			name, from := defaultExport(v.path, string(data))
			switch {
			case name != "" && symbols.ValidName(name) && !slices.Contains(out, name):
				out = append(out, name)
			case from != "":
				want = append(want, moduleFiles(path.Join(path.Dir(v.path), from))...)
				want = append(want, moduleFiles(path.Join(path.Dir(v.path), from, "index"))...)
			}
		}
	}
	return out
}
