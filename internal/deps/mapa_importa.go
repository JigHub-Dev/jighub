package deps

// Las importaciones del mapa de dependencias (mapa.go): en qué archivos de un proyecto se importa lo que toma de otro. Solo
// Go, JavaScript y TypeScript, Python y Rust, leyendo el texto; con topes y un plazo.

import (
	"context"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/ajeno"
	"jighub/internal/symbols"
)

const (
	maxMapSources     = 600 // archivos de código que se leen en toda la petición
	maxProjectSources = 60  // y de cada proyecto
	maxSourceBytes    = 256 << 10
	maxEdgeImports    = 5
	maxSpecsPerFile   = 500
	mapImportsTime    = 10 * time.Second
)

var importExts = map[string][]string{
	"Go":        {".go"},
	"npm":       {".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".mts", ".cts"},
	"PyPI":      {".py"},
	"crates.io": {".rs"},
}

var (
	jsSpecRE   = regexp.MustCompile(`(?:\bfrom|\bimport|\brequire\s*\(|\bimport\s*\()\s*["']([^"'\n]{1,214})["']`)
	pyImportRE = regexp.MustCompile(`(?m)^[ \t]*(?:from[ \t]+([A-Za-z_][\w.]*)[ \t]+import\b|import[ \t]+([A-Za-z_][\w.,\t ]*))`)
	rustPathRE = regexp.MustCompile(`\b([A-Za-z_]\w*)::|\b(?:use|extern[ \t]+crate)[ \t]+([A-Za-z_]\w*)`)
)

// importsOf son las especificaciones que importa un archivo, sin lo que está en comentarios o cadenas.
func importsOf(file string, data []byte) (out []string) {
	defer ajeno.Red("deps.importaciones", func(error) { out = nil })
	ext := strings.ToLower(path.Ext(file))
	// add apunta cada especificación una vez y hasta el tope, también las de Go: cada una se cruza con todos los paquetes.
	listed := map[string]bool{}
	add := func(spec string) {
		if spec != "" && len(out) < maxSpecsPerFile && !listed[spec] {
			listed[spec] = true
			out = append(out, spec)
		}
	}
	if ext == ".go" {
		f, _ := parser.ParseFile(token.NewFileSet(), "x.go", data, parser.ImportsOnly)
		if f == nil {
			return nil
		}
		for _, im := range f.Imports {
			if spec, err := strconv.Unquote(im.Path.Value); err == nil {
				add(spec)
			}
		}
		return out
	}
	src := symbols.Normalize(data)
	masked := symbols.Mask(symbols.LangOf(file), src)
	// outside: la sentencia empieza fuera de un comentario y de una cadena.
	outside := func(at int) bool { return at < len(masked) && masked[at] == src[at] }
	group := func(m []int, n int) string {
		if m[2*n] < 0 {
			return ""
		}
		return src[m[2*n]:m[2*n+1]]
	}
	switch {
	case slices.Contains(importExts["npm"], ext):
		for _, m := range jsSpecRE.FindAllStringSubmatchIndex(src, 2*maxSpecsPerFile) {
			if outside(m[0]) {
				add(group(m, 1))
			}
		}
	case ext == ".py":
		for _, m := range pyImportRE.FindAllStringSubmatchIndex(masked, maxSpecsPerFile) {
			add(group(m, 1))
			for _, item := range strings.Split(group(m, 2), ",") {
				if f := strings.Fields(item); len(f) > 0 {
					add(f[0])
				}
			}
		}
	case ext == ".rs":
		for _, m := range rustPathRE.FindAllStringSubmatchIndex(masked, 4*maxSpecsPerFile) {
			add(group(m, 1))
			add(group(m, 2))
		}
	}
	return out
}

// importsPackage dice si la especificación importa el paquete.
func importsPackage(ecosystem, name, spec string) bool {
	switch ecosystem {
	case "Go", "npm":
		return spec == name || strings.HasPrefix(spec, name+"/")
	case "PyPI":
		top, _, _ := strings.Cut(spec, ".")
		return pypiName(top) == pypiName(name)
	case "crates.io":
		return spec == strings.ReplaceAll(name, "-", "_")
	}
	return false
}

// importWord es cómo suele aparecer el paquete en el código: sirve para leer antes esos archivos.
func importWord(name string) string {
	name = name[strings.LastIndexByte(name, '/')+1:]
	return strings.ReplaceAll(name, "-", "_")
}

// mapImports apunta en cada relación los archivos que importan sus paquetes. partial: quedó código sin mirar.
func (s *Service) mapImports(ctx context.Context, read Reader, members []MapMember, edges []MapEdge) (partial bool, err error) {
	deadline, budget := time.Now().Add(mapImportsTime), maxMapSources
	for _, m := range members {
		var mine []int
		exts, words, checkable := []string{}, []string{}, map[int]bool{}
		used := map[string][]string{} // ecosistema → paquetes que toma de otros
		for i, e := range edges {
			if e.From != m.Name {
				continue
			}
			mine = append(mine, i)
			checkable[i] = true
			for _, u := range e.Packages {
				list := importExts[u.Ecosystem]
				if list == nil {
					checkable[i] = false
					continue
				}
				for _, x := range list {
					if !slices.Contains(exts, x) {
						exts = append(exts, x)
					}
				}
				if !slices.Contains(used[u.Ecosystem], u.Name) {
					used[u.Ecosystem] = append(used[u.Ecosystem], u.Name)
					words = append(words, importWord(u.Name))
				}
			}
		}
		if len(exts) == 0 || m.Project.JigdDoubtMs != nil || m.Project.JigdUnlinkedName != nil {
			continue
		}
		last := map[int]string{} // para contar cada archivo una vez
		complete, err := s.importsIn(ctx, read, m, exts, words, &budget, deadline, func(file string, specs []string) {
			for eco, names := range used {
				if !slices.Contains(importExts[eco], strings.ToLower(path.Ext(file))) {
					continue
				}
				for _, spec := range specs {
					// Con módulos anidados manda el nombre más largo.
					best := ""
					for _, n := range names {
						if len(n) > len(best) && importsPackage(eco, n, spec) {
							best = n
						}
					}
					if best == "" {
						continue
					}
					for _, i := range mine {
						e := &edges[i]
						if !slices.ContainsFunc(e.Packages, func(u MapUse) bool { return u.Ecosystem == eco && u.Name == best }) {
							continue
						}
						if last[i] == file {
							continue
						}
						last[i] = file
						if len(e.Imports) < maxEdgeImports {
							e.Imports = append(e.Imports, file)
						}
						e.ImportFiles++
					}
				}
			}
		})
		if err != nil {
			return false, err
		}
		partial = partial || !complete
		for _, i := range mine {
			edges[i].ImportsComplete = complete && checkable[i]
		}
	}
	return partial, nil
}

// importsIn lee el código de un proyecto, primero los archivos que nombran algún paquete según el índice de símbolos. complete:
// se leyeron todos los de esas extensiones.
func (s *Service) importsIn(ctx context.Context, read Reader, m MapMember, exts, words []string, budget *int, deadline time.Time,
	seen func(file string, specs []string)) (complete bool, err error) {
	rows, err := s.Pool.Query(ctx, `SELECT c.path, c.tx, c.size FROM path_current c
		LEFT JOIN symbol_file f ON f.project_id = c.project_id AND f.path = c.path AND f.tx = c.tx
		WHERE c.project_id = $1 AND c.live AND lower(substring(c.path from '\.[^./]+$')) = ANY($2::text[])
			AND c.path !~ '(^|/)(node_modules|vendor|bower_components|testdata|\.venv|venv|site-packages)/'
		ORDER BY coalesce(f.words && $3::text[], false) DESC, length(c.path), c.path LIMIT $4`,
		m.Project.ID, exts, words, maxProjectSources+1)
	if err != nil {
		return false, err
	}
	type source struct {
		path     string
		tx, size int64
	}
	var list []source
	defer rows.Close()
	for rows.Next() {
		var f source
		if err := rows.Scan(&f.path, &f.tx, &f.size); err != nil {
			return false, err
		}
		list = append(list, f)
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	rows.Close()
	complete = true
	if len(list) > maxProjectSources {
		list, complete = list[:maxProjectSources], false
	}
	for _, f := range list {
		if f.size > maxSourceBytes || *budget <= 0 || time.Now().After(deadline) {
			complete = false
			continue
		}
		*budget--
		data, _, err := read.ReadFile(ctx, m.Project.JigdProject, uint64(f.tx), f.path, maxSourceBytes)
		if err != nil {
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			complete = false
			continue
		}
		seen(f.path, importsOf(f.path, data))
	}
	return complete, nil
}
