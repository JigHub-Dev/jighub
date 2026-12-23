package usos

// Inclusiones transitivas de C y C++ (docs/diseno/SIMBOLOS.md): quien incluye una cabecera paraguas del proyecto que define, o
// una cabecera propia que a su vez incluye la de fuera, también usa lo que declara. Se siguen solo las cabeceras que hace falta
// abrir, desde la inclusión que está en el archivo; lo ya visto no se repite (un ciclo se recorre una vez) y todo lleva tope.
// Lo que llega así es siempre «posible»: el preprocesador puede dejar fuera una inclusión y aquí no se evalúa.

import (
	"context"
	"path"
	"slices"
	"strings"

	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/symbols"
)

const (
	maxIncludeDepth = 5   // cabeceras encadenadas
	maxIncludeSteps = 24  // cabeceras que se siguen desde una inclusión
	maxHeaderReads  = 120 // cabeceras que se buscan en toda la petición
	maxIncludes     = 100 // inclusiones que se miran de cada una
	maxIncludeRoots = 40  // inclusiones de un archivo que se siguen
)

// header es una cabecera ya leída y lo que ella incluye; path vacío: no está en ese proyecto.
type header struct {
	path     string
	includes []string
}

// includesOf son las cabeceras que no son del sistema que incluye un archivo.
func includesOf(file, raw string) []string {
	src, masked := maskedSource(file, raw)
	var out []string
	quoted(src, masked, cIncludeRE, func(spec string, _, _ int) {
		if len(out) < maxIncludes && !cSystemHeader(spec) && !slices.Contains(out, spec) {
			out = append(out, spec)
		}
	})
	return out
}

// header busca en p la cabecera que spec trae desde el archivo from: en su carpeta primero y si no por el final de la ruta.
func (s Search) header(ctx context.Context, p store.Project, from, spec string) header {
	near := ""
	if from != "" {
		if j := path.Join(path.Dir(from), spec); j != ".." && !strings.HasPrefix(j, "../") {
			near = j
		}
	}
	suffix := spec
	if strings.HasPrefix(suffix, "/") || strings.Contains("/"+suffix+"/", "/../") || strings.Contains("/"+suffix+"/", "/./") {
		suffix = "" // una ruta con `..` solo vale desde su carpeta
	}
	key := p.ID.String() + "\x00" + near + "\x00" + suffix
	if h, ok := s.headers[key]; ok {
		return h
	}
	if s.headers == nil || len(s.headers) >= maxHeaderReads || !cHeader(spec) {
		return header{}
	}
	var h header
	defer func() { s.headers[key] = h }()
	ctx = rls.WithOrg(ctx, p.OrgID)
	found, err := s.versions(ctx, `SELECT path, tx FROM path_current
		WHERE project_id = $1 AND live AND name_lower = $2
		  AND (path = $3 OR ($4::text <> '' AND right('/' || path, length($4::text) + 1) = '/' || $4))
		ORDER BY (path = $3) DESC, length(path), path LIMIT 1`, p.ID, strings.ToLower(path.Base(spec)), near, suffix)
	if err != nil || len(found) == 0 {
		return h
	}
	data, _, err := s.JD.ReadFile(ctx, p.JigdProject, uint64(found[0].tx), found[0].path, symbols.MaxBytes)
	if err != nil {
		return h
	}
	h = header{path: found[0].path, includes: includesOf(found[0].path, string(data))}
	return h
}

// includeReaches dice si la inclusión spec del archivo file, del proyecto user, acaba trayendo la cabecera de o. open(p, from, spec) da
// una cabecera; declared dice que user declara la dependencia: sin eso, `<x.h>` sin carpeta no se busca fuera de user.
func includeReaches(o *Origin, user store.Project, file, spec string, declared bool, open func(p store.Project, from, spec string) header) bool {
	type node struct {
		p          store.Project
		from, spec string
		depth      int
	}
	queue := []node{{user, file, spec, 0}}
	seen := map[string]bool{}
	for step := 0; len(queue) > 0 && step < maxIncludeSteps; step++ {
		n := queue[0]
		queue = queue[1:]
		at := n.p
		h := open(at, n.from, n.spec)
		if h.path == "" && at.ID != o.home.ID && (declared || strings.Contains(n.spec, "/")) {
			at = o.home
			h = open(at, "", n.spec)
		}
		key := at.ID.String() + "\x00" + h.path
		if h.path == "" || seen[key] {
			continue
		}
		seen[key] = true
		home := at.ID == o.home.ID
		if home && h.path == o.header {
			return true
		}
		for _, inc := range h.includes {
			if !home && slices.Contains(o.Exact, inc) { // una cabecera propia que incluye la de fuera por su ruta
				return true
			}
			if n.depth+1 < maxIncludeDepth && len(queue) < maxIncludeSteps {
				queue = append(queue, node{at, h.path, inc, n.depth + 1})
			}
		}
	}
	return false
}
