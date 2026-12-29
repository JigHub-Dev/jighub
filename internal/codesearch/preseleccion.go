package codesearch

// Qué archivos hay que leer para no dejarse ninguno con el texto (reemplazar). El buscador no mira algunos (grandes, líneas
// larguísimas, no UTF-8) ni dice cuáles: se le pregunta qué archivos llevan el texto y cuáles ha mirado, y solo se aparta el
// que miró y no lo lleva. Ante cualquier duda se leen todos.

import (
	"context"
	"regexp/syntax"
	"slices"
	"strings"
	"time"
	"unicode"

	"jighub/internal/jigd"
)

// MayHold son los archivos de files, en su orden, que pueden llevar lo que busca m.
func MayHold(ctx context.Context, e Engine, files []File, m *Matcher) []File {
	if m == nil || len(files) == 0 {
		return files
	}
	query, ok := preselectQuery(m)
	if !ok {
		return files
	}
	sorted := slices.SortedFunc(slices.Values(files), func(a, b File) int { return strings.Compare(a.Path, b.Path) })
	end := time.Now().Add(engineMaxDeadline)
	holds, ok := e.listed(ctx, query, sorted, end)
	if !ok {
		return files
	}
	// Una línea con algún carácter: todo archivo de texto que el buscador mira y no está en blanco.
	seen, ok := e.listed(ctx, jigd.CodeSearchArgs{Query: ".", Regex: true, Case: true}, sorted, end)
	if !ok {
		return files
	}
	var keep []File
	for _, f := range files {
		if holds[f.Path] || !seen[f.Path] {
			keep = append(keep, f)
		}
	}
	return keep
}

// listed son las rutas que contesta el buscador a query, con todas sus páginas; falso si no se sabe entero.
func (e Engine) listed(ctx context.Context, query jigd.CodeSearchArgs, sorted []File, end time.Time) (map[string]bool, bool) {
	query.At, query.MaxFiles, query.MaxLines, query.PerFile = e.Tx, engineMaxFiles, engineMaxLines, 1
	req := Request{Files: sorted}
	out := map[string]bool{}
	filtered := len(sorted) < e.Tree
	for next := 0; next < len(sorted); {
		upTo := len(sorted)
		if filtered {
			query.Paths = req.pathsFrom(next)
			if len(query.Paths) == 0 {
				return nil, false
			}
			upTo = next + len(query.Paths)
		}
		for query.After = ""; ; {
			if query.Deadline = min(time.Until(end), engineMaxDeadline); query.Deadline < time.Millisecond {
				return nil, false
			}
			r, err := e.ask(ctx, query)
			if err != nil {
				return nil, false
			}
			for _, f := range r.Files {
				out[f.Path] = true
			}
			if r.Cut == "" {
				break
			}
			if r.Next <= query.After {
				return nil, false
			}
			query.After = r.Next
		}
		next = upTo
	}
	return out, true
}

// preselectQuery es lo que se le pregunta por m. Para el buscador un «\r» suelto también acaba la línea, y para reemplazar no:
// una expresión que pueda pasar por encima de uno se pregunta por un texto suyo obligado, y sin él no se preselecciona.
func preselectQuery(m *Matcher) (jigd.CodeSearchArgs, bool) {
	tree, err := syntax.Parse(m.Re.String(), syntax.Perl)
	if err != nil {
		return jigd.CodeSearchArgs{}, false
	}
	if m.engine.Query != "" && !takesCR(tree) {
		return m.engine, true
	}
	lit, fold := requiredText(tree)
	if lit == "" || strings.ContainsAny(lit, "\r\n") {
		return jigd.CodeSearchArgs{}, false
	}
	return jigd.CodeSearchArgs{Query: lit, Case: !fold}, true
}

// takesCR dice si alguna coincidencia de re puede llevar un «\r».
func takesCR(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		return true
	case syntax.OpLiteral:
		return slices.ContainsFunc(re.Rune, func(r rune) bool { return r == '\r' })
	case syntax.OpCharClass:
		for i := 0; i+1 < len(re.Rune); i += 2 {
			if re.Rune[i] <= '\r' && '\r' <= re.Rune[i+1] {
				return true
			}
		}
	}
	return slices.ContainsFunc(re.Sub, takesCR)
}

// requiredText es el texto fijo más largo que toda coincidencia de re lleva; fold, sin mirar mayúsculas.
func requiredText(re *syntax.Regexp) (lit string, fold bool) {
	switch re.Op {
	case syntax.OpLiteral:
		fold = re.Flags&syntax.FoldCase != 0 && slices.ContainsFunc(re.Rune, func(r rune) bool { return unicode.SimpleFold(r) != r })
		return string(re.Rune), fold
	case syntax.OpCapture, syntax.OpPlus:
		return requiredText(re.Sub[0])
	case syntax.OpConcat:
		for _, sub := range re.Sub {
			if s, f := requiredText(sub); len(s) > len(lit) {
				lit, fold = s, f
			}
		}
	}
	return lit, fold
}
