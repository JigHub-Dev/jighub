package web

// Cuando lo buscado es un identificador, la búsqueda de texto dice además dónde se define (índice de símbolos).

import (
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/codesearch"
	"jighub/internal/store"
	"jighub/internal/symbols"
)

const textDefs = 5

// DefHit es una definición de lo buscado.
type DefHit struct {
	Kind string // «función», «tipo»…
	At   string // ruta:línea
	Href string
}

// searchDefs son las definiciones de pat en los archivos de files (ya filtrados, en orden de ruta). Es un añadido: con lo que
// falte o falle no enseña nada, y lo que aún no esté indexado sale en una búsqueda posterior.
func (s *Server) searchDefs(ctx context.Context, p store.Project, tx uint64, pat string, files []codesearch.File, l codeLinks) []DefHit {
	if len(pat) < 2 || !symbols.ValidName(pat) || !s.ensurePaths(ctx, p, tx) {
		return nil
	}
	dctx, stop := symDeadline(ctx)
	defer stop()
	defs, err := s.symService().Defs(dctx, p, tx, pat, 4*textDefs)
	if err != nil {
		return nil
	}
	if len(defs) == 0 {
		s.kickSymbols(ctx, p, tx)
		return nil
	}
	var out []DefHit
	for _, d := range defs {
		if _, in := slices.BinarySearchFunc(files, d.Path, func(f codesearch.File, path string) int { return strings.Compare(f.Path, path) }); !in {
			continue
		}
		line := strconv.Itoa(d.Line)
		if out = append(out, DefHit{Kind: symKindLabel(d.Kind), At: d.Path + ":" + line, Href: l.PermaFile(d.Path) + "#L" + line}); len(out) == textDefs {
			break
		}
	}
	return out
}

// symbolFilterHref es adónde va «símbolo:Nombre»: no es texto que buscar sino la página de símbolos. "" si la consulta es otra
// cosa (con más palabras, se busca tal cual).
func symbolFilterHref(base string, q url.Values) string {
	raw := strings.TrimSpace(q.Get("q"))
	key, name, found := strings.Cut(raw, ":")
	switch strings.ToLower(key) {
	case "símbolo", "simbolo", "symbol":
	default:
		return ""
	}
	if !found || name == "" || len(name) > 100 || strings.ContainsAny(name, " \t:\"") {
		return ""
	}
	v := url.Values{"q": {name}}
	if en := strings.TrimSpace(q.Get("en")); en != "" {
		v.Set("en", en)
	}
	return base + "/simbolos?" + v.Encode()
}
