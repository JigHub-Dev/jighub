package fakejigd

// `code_search` como el de jighubd, sin índice: busca de verdad en los archivos del @N, con sus topes y sin mirar lo que él no
// mira (más de 1 MiB, líneas de más de 20.000 bytes, lo que no es UTF-8 o lleva un NUL).

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"jighub/internal/jigd"
)

const (
	largest     = 1 << 20
	longestLine = 20_000
)

func texts(v any) []string {
	list, _ := v.([]any)
	out := make([]string, 0, len(list))
	for _, x := range list {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}

// lines son las líneas que se buscan de un contenido; nil si no se mira. Un «\r» también acaba la línea.
func lines(content string) []string {
	if len(content) > largest || strings.IndexByte(content, 0) >= 0 || !utf8.ValidString(content) {
		return nil
	}
	content = strings.ReplaceAll(strings.ReplaceAll(content, "\r\n", "\n"), "\r", "\n")
	out := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	for _, l := range out {
		if len(l) > longestLine {
			return nil
		}
	}
	return out
}

func (s *Server) search(tx int, args map[string]any) (any, *jigd.Error) {
	query, _ := args["query"].(string)
	expr := query
	if args["regex"] != true {
		expr = regexp.QuoteMeta(query)
	}
	// La traducción para el motor pide los bordes de palabra ASCII con una bandera que Go no tiene: los suyos ya lo son.
	expr = strings.NewReplacer(`(?-u:\b)`, `\b`, `(?-u:\B)`, `\B`).Replace(expr)
	if args["case"] != true {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return nil, &jigd.Error{Code: "InvalidArgument", Message: err.Error()}
	}
	all, none := texts(args["all"]), texts(args["none"])
	lower := args["case"] != true
	has := func(content, text string) bool {
		if lower {
			content, text = strings.ToLower(content), strings.ToLower(text)
		}
		return strings.Contains(content, text)
	}
	paths := texts(args["paths"])
	after, _ := args["after"].(string)
	around, perFile := num(args["context"]), num(args["per_file"])
	maxFiles, maxLines := num(args["max_files"]), num(args["max_lines"])
	names := []string{}
	for p := range s.files(tx) {
		if p > after && (len(paths) == 0 || slices.Contains(paths, p)) {
			names = append(names, p)
		}
	}
	slices.Sort(names)
	files := []any{}
	var cut, next any
	sent := 0
	for i, name := range names {
		content := s.files(tx)[name]
		if slices.ContainsFunc(all, func(t string) bool { return !has(content, t) }) ||
			slices.ContainsFunc(none, func(t string) bool { return has(content, t) }) {
			continue
		}
		text := lines(content)
		hits := map[int][][]int{}
		var order []int
		total, matches := 0, 0
		for n, l := range text {
			spans := slices.DeleteFunc(re.FindAllStringIndex(l, -1), func(sp []int) bool { return sp[0] == sp[1] })
			if len(spans) == 0 {
				continue
			}
			total, matches = total+1, matches+len(spans)
			if len(order) < perFile {
				hits[n], order = spans, append(order, n)
			}
		}
		if total == 0 {
			continue
		}
		out := []any{}
		last := -1
		for _, n := range order {
			for k := max(n-around, last+1); k <= min(n+around, len(text)-1); k++ {
				spans := hits[k]
				if spans == nil {
					spans = [][]int{}
				}
				out = append(out, map[string]any{"n": k + 1, "text": text[k], "spans": spans, "matches": len(spans)})
				last = k
			}
		}
		file := map[string]any{"path": name, "tx": s.lastTx(tx, name), "lines": out, "more": total > len(order)}
		if total > len(order) && args["totals"] == true {
			file["total"] = map[string]any{"lines": total, "matches": matches}
		}
		files = append(files, file)
		sent += len(out)
		if i < len(names)-1 && (len(files) >= maxFiles || sent >= maxLines) {
			cut, next = "files", name
			if sent >= maxLines {
				cut = "lines"
			}
			break
		}
	}
	return map[string]any{"state": "ready", "indexed": true, "at": tx, "files": files, "cut": cut, "next": next}, nil
}
