package analysis

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"jighub/internal/ajeno"
)

// Casar las rutas de un informe XML con los archivos del @N. Cobertura nombra cada archivo respecto de unas carpetas <source>
// que suelen ser absolutas y del runner; JaCoCo, por paquete, sin decir en qué carpeta empiezan los paquetes. No se adivina: lo
// que no casa con ningún archivo, o casa con varios, se cuenta y no se guarda. Solo se guardan rutas que están en el árbol, así
// que nada puede salir del proyecto.

// Topes al listar el árbol de un @N.
const (
	MaxTreeDirs  = 10_000
	MaxTreeFiles = 200_000
	maxBaseDepth = 16 // carpetas del final de un <source> que se prueban
	maxParts     = 32 // carpetas de una ruta que se comparan por el final
)

// ErrTreeTooBig: el árbol pasa de los topes.
var ErrTreeTooBig = errors.New("el proyecto tiene demasiados archivos para casar las rutas: di en source_root la carpeta del informe") // idioma: no

// Node es una entrada de una carpeta del árbol.
type Node struct {
	Path      string
	Dir, File bool
}

// Folder limpia una carpeta del proyecto escrita por quien envía; vacía es la raíz.
func Folder(raw string) (string, bool) {
	s := strings.Trim(raw, "/")
	if s == "" {
		return "", true
	}
	p := cleanPath(s, "", false)
	return p, p != ""
}

// TreeFiles son los archivos de folder y de sus carpetas; list lee una.
func TreeFiles(folder string, list func(dir string) ([]Node, error)) ([]string, error) {
	dirs := []string{folder}
	var files []string
	for i := 0; i < len(dirs); i++ {
		nodes, err := list(dirs[i])
		if err != nil {
			return nil, err
		}
		for _, n := range nodes {
			switch {
			case n.Dir:
				dirs = append(dirs, n.Path)
			case n.File && cleanPath(n.Path, "", false) == n.Path:
				files = append(files, n.Path)
			}
		}
		if len(dirs) > MaxTreeDirs || len(files) > MaxTreeFiles {
			return nil, ErrTreeTooBig
		}
	}
	return files, nil
}

// slashes deja una ruta del informe con «/», sin «.» ni barras repetidas, y conserva la barra o la unidad del principio. Con
// «..» no se casa.
func slashes(s string) (string, bool) {
	parts := strings.Split(strings.ReplaceAll(strings.TrimSpace(s), "\\", "/"), "/")
	abs := len(parts) > 1 && parts[0] == ""
	var out []string
	for _, p := range parts {
		switch p {
		case "..":
			return "", false
		case "", ".":
		default:
			out = append(out, p)
		}
	}
	joined := strings.Join(out, "/")
	if abs {
		joined = "/" + joined
	}
	return joined, true
}

func drive(s string) bool {
	return len(s) >= 2 && s[1] == ':' && (s[0]|0x20) >= 'a' && (s[0]|0x20) <= 'z' && (len(s) == 2 || s[2] == '/')
}

func isAbs(s string) bool { return strings.HasPrefix(s, "/") || drive(s) }

// isRoot: un <source> que es la raíz del disco deja el nombre del archivo como una ruta absoluta.
func isRoot(s string) bool { return s == "/" || len(s) == 2 && drive(s) }

func join(dir, name string) string {
	switch {
	case dir == "":
		return name
	case name == "":
		return dir
	}
	return strings.TrimSuffix(dir, "/") + "/" + name
}

// under quita de s el principio que sobra, por carpetas enteras.
func under(s, prefix string) (string, bool) {
	if prefix == "" {
		return s, false
	}
	p := strings.TrimSuffix(prefix, "/")
	if s == p {
		return "", true
	}
	rest, found := strings.CutPrefix(s, p+"/")
	if !found {
		return s, false
	}
	return rest, true
}

// tail deja de s como mucho las últimas maxParts carpetas.
func tail(s string) string {
	n := 0
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == '/' {
			if n++; n == maxParts {
				return s[i+1:]
			}
		}
	}
	return s
}

// longest es el final más largo de una ruta absoluta que es un archivo del @N, con dos partes por lo menos: el nombre suelto
// casaría con cualquiera que se llame igual.
func longest(full string, set map[string]bool) (string, bool) {
	for s := tail(strings.TrimPrefix(full, "/")); strings.Contains(s, "/"); s = s[strings.IndexByte(s, '/')+1:] {
		if set[s] {
			return s, true
		}
	}
	return "", false
}

// base elige a qué carpeta del proyecto corresponde un <source>: de las que puede ser, la que casa más archivos del informe (a
// igualdad, la que más dice). Todos los archivos de ese <source> se buscan después solo ahí.
func base(source, strip, folder string, names []string, set map[string]bool) (string, bool) {
	var candidates []string
	if rest, ok := under(source, strip); ok {
		candidates = []string{rest}
	} else if isAbs(source) {
		parts := strings.Split(strings.Trim(source, "/"), "/")
		candidates = []string{""}
		for k := 1; k <= min(len(parts), maxBaseDepth); k++ {
			candidates = append(candidates, strings.Join(parts[len(parts)-k:], "/"))
		}
	} else {
		candidates = []string{source}
		if folder != "" {
			candidates = append(candidates, join(folder, source))
		}
	}
	best, score := "", 0
	for _, c := range candidates {
		n := 0
		for _, name := range names {
			if set[join(c, name)] {
				n++
			}
		}
		if n > 0 && n >= score {
			best, score = c, n
		}
	}
	return best, score > 0
}

// cobertura casa los nombres de un informe Cobertura: nombre del informe → archivo del @N.
func (x *XMLReport) cobertura(raws []string, set map[string]bool, strip, folder string) map[string]string {
	names := make(map[string]string, len(raws)) // del informe → limpio
	var relative []string
	for _, raw := range raws {
		if name, ok := slashes(raw); ok && name != "" {
			names[raw] = name
			if !isAbs(name) {
				relative = append(relative, name)
			}
		}
	}
	var sources, bases []string
	for _, s := range x.sources {
		if clean, ok := slashes(s); ok {
			sources = append(sources, clean)
			if b, found := base(clean, strip, folder, relative, set); found {
				bases = append(bases, b)
			}
		}
	}
	exact := func(name string) (string, bool) {
		if set[name] {
			return name, true
		}
		if p := join(folder, name); set[p] {
			return p, true
		}
		return "", false
	}
	out := map[string]string{}
	for raw, name := range names {
		var path string
		var ok bool
		if rest, stripped := under(name, strip); stripped {
			path, ok = exact(rest)
		} else if isAbs(name) {
			path, ok = longest(name, set)
		} else if len(sources) == 0 {
			path, ok = exact(name)
		} else {
			var found []string
			for _, b := range bases {
				if p := join(b, name); set[p] && !slices.Contains(found, p) {
					found = append(found, p)
				}
			}
			if len(found) == 0 {
				for _, s := range sources {
					if !isRoot(s) {
						continue
					}
					if p, hit := longest(join(s, name), set); hit && !slices.Contains(found, p) {
						found = append(found, p)
					}
				}
			}
			if len(found) == 1 {
				path, ok = found[0], true
			}
		}
		if ok {
			out[raw] = path
		}
	}
	return out
}

// jacoco casa «paquete/Archivo» por el final: vale si hay un solo archivo del @N que termine así. Si hay varios y el informe
// agregado dice el módulo (<group>), vale el único que tenga una carpeta con ese nombre antes del paquete.
func jacoco(raws, files []string, strip string) map[string]string {
	type named struct{ group, name string }
	want := map[string][]string{}
	names := make(map[string]named, len(raws))
	for _, raw := range raws {
		group, rest, grouped := strings.Cut(raw, groupSep)
		if !grouped {
			group, rest = "", raw
		}
		name, ok := slashes(rest)
		if !ok {
			continue
		}
		name, _ = under(name, strip)
		if name == "" || isAbs(name) {
			continue
		}
		names[raw] = named{group, name}
		want[name] = nil
	}
	for _, f := range files {
		for s := tail(f); ; {
			if found, ok := want[s]; ok {
				want[s] = append(found, f)
			}
			i := strings.IndexByte(s, '/')
			if i < 0 {
				break
			}
			s = s[i+1:]
		}
	}
	out := map[string]string{}
	for raw, n := range names {
		found := want[n.name]
		if len(found) > 1 && n.group != "" {
			var in []string
			for _, f := range found {
				if strings.Contains("/"+strings.TrimSuffix(f, n.name), "/"+n.group+"/") {
					in = append(in, f)
				}
			}
			found = in
		}
		if len(found) == 1 {
			out[raw] = found[0]
		}
	}
	return out
}

// Match casa los archivos del informe con files, los del @N dentro de folder. strip es el principio de las rutas que sobra.
func (x *XMLReport) Match(files []string, strip, folder string) (out Coverage, err error) {
	defer ajeno.Red("cobertura", func(error) { out, err = Coverage{}, badReport("no se pudo analizar el informe") }) // idioma: no
	return x.matchHere(files, strip, folder)
}

func (x *XMLReport) matchHere(files []string, strip, folder string) (Coverage, error) {
	strip, ok := slashes(strip)
	if !ok {
		return Coverage{}, badReport("strip_prefix no puede llevar «..»") // idioma: no
	}
	var raws []string // los que dicen algo de alguna línea
	for raw, a := range x.p.files {
		if len(a.all) > 0 {
			raws = append(raws, raw)
		}
	}
	slices.Sort(raws)
	var paths map[string]string
	if x.format == FormatJaCoCo {
		paths = jacoco(raws, files, strip)
	} else {
		set := make(map[string]bool, len(files))
		for _, f := range files {
			set[f] = true
		}
		paths = x.cobertura(raws, set, strip, folder)
	}
	merged := &coverParser{files: map[string]*acc{}, bad: x.p.bad}
	unmatched := 0
	var missing []string
	for _, raw := range raws {
		path, found := paths[raw]
		if !found {
			unmatched++
			_, name, grouped := strings.Cut(raw, groupSep)
			if !grouped {
				name = raw
			}
			if name = line(name, MaxPath); len(missing) < MaxUnmatched && !slices.Contains(missing, name) {
				missing = append(missing, name)
			}
			continue
		}
		a := merged.files[path]
		if a == nil {
			a = &acc{}
			merged.files[path] = a
		}
		a.all = append(a.all, x.p.files[raw].all...)
		a.hit = append(a.hit, x.p.files[raw].hit...)
	}
	if len(merged.files) == 0 {
		if unmatched > 0 {
			var examples []string
			for _, name := range missing[:min(len(missing), 3)] {
				examples = append(examples, "«"+line(name, 200)+"»")
			}
			return Coverage{}, badReport(fmt.Sprintf("ninguno de los %d archivos del informe casa con un archivo de ese @N: revisa strip_prefix y source_root. El informe los nombra así: %s", unmatched, strings.Join(examples, ", "))) // idioma: no
		}
		return Coverage{}, badReport("el informe no dice nada de ninguna línea") // idioma: no
	}
	out := merged.result()
	out.Unmatched, out.UnmatchedFiles = unmatched, missing
	return out, nil
}
