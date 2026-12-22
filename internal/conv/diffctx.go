package conv

import "strings"

// ContextFromDiff busca en el diff unificado de un archivo (el texto que da jigd) la línea `line` del lado `side` y
// devuelve hasta `before` líneas anteriores más la propia, que va marcada. Sirve para que un comentario por línea
// guarde lo que se veía cuando se escribió, y para comprobar que la línea existe en el diff.
func ContextFromDiff(diff, side string, line, before int) ([]CtxLine, bool) {
	rows := diffRows(diff)
	for i, r := range rows {
		if n, ok := onSide(r, side); !ok || n != line {
			continue
		}
		from := max(0, i-before)
		out := append([]CtxLine(nil), rows[from:i+1]...)
		out[len(out)-1].Sel = true
		for k := range out {
			out[k].Text = clipCtx(out[k].Text)
		}
		return out, true
	}
	return nil, false
}

// Relocate busca en el diff de otra versión la línea de un comentario: la del mismo número si ella y las guardadas justo antes
// dicen lo mismo y, si no, la única del archivo que lo cumpla.
func Relocate(diff string, a *CommentAnchor) (int, bool) {
	var want []string // la línea comentada y las seguidas de antes, hacia atrás
	for i, next := len(a.Ctx)-1, a.Line; i >= 0; i-- {
		if n, ok := onSide(a.Ctx[i], a.Side); ok {
			if n != next {
				break
			}
			want, next = append(want, a.Ctx[i].Text), next-1
		}
	}
	if len(want) == 0 {
		return 0, false
	}
	text := map[int]string{}
	var lines []int
	for _, r := range diffRows(diff) {
		if n, ok := onSide(r, a.Side); ok {
			text[n] = clipCtx(r.Text)
			lines = append(lines, n)
		}
	}
	same := func(at int) bool {
		for k, w := range want {
			if t, ok := text[at-k]; !ok || t != w {
				return false
			}
		}
		return true
	}
	if same(a.Line) {
		return a.Line, true
	}
	found, hits := 0, 0
	for _, n := range lines {
		if same(n) {
			found, hits = n, hits+1
		}
	}
	return found, hits == 1
}

// onSide es el número de la fila en ese lado, si está en él.
func onSide(r CtxLine, side string) (int, bool) {
	switch side {
	case "new":
		return r.New, r.Op != "-"
	case "old":
		return r.Old, r.Op != "+"
	}
	return 0, false
}

func clipCtx(s string) string {
	if len(s) > 400 {
		return s[:400] + "…"
	}
	return s
}

func diffRows(diff string) []CtxLine {
	var rows []CtxLine
	o, n := 0, 0
	in := false
	for _, t := range strings.Split(diff, "\n") {
		if strings.HasPrefix(t, "@@") {
			o, n = parseHunk(t)
			in = true
			continue
		}
		if !in || t == "" {
			continue
		}
		switch t[0] {
		case '+':
			rows = append(rows, CtxLine{Op: "+", New: n, Text: t[1:]})
			n++
		case '-':
			rows = append(rows, CtxLine{Op: "-", Old: o, Text: t[1:]})
			o++
		case '\\':
		default:
			rows = append(rows, CtxLine{Op: " ", Old: o, New: n, Text: strings.TrimPrefix(t, " ")})
			o++
			n++
		}
	}
	return rows
}

// parseHunk lee «@@ -a,b +c,d @@» y devuelve las líneas iniciales de cada lado.
func parseHunk(h string) (old, new int) {
	f := strings.Fields(h)
	if len(f) < 3 {
		return 0, 0
	}
	return num(f[1]), num(f[2])
}

func num(s string) int {
	s = strings.TrimLeft(s, "+-")
	if i := strings.IndexByte(s, ','); i >= 0 {
		s = s[:i]
	}
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}
