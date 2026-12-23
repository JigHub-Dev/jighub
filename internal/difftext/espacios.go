package difftext

// Recortar un diff para leerlo gastando menos: lo que solo difiere en espacios como `git diff -w` sobre el diff ya calculado
// (lo mismo que hace web/src/js/espacios.js), y menos contexto. El resultado es para leer, no para aplicar.

import (
	"slices"
	"strconv"
	"strings"
)

// FullContext es el contexto con que llegan los diffs de jig y de jighub: no se puede pedir más.
const FullContext = 3

// maxPairs: con más quitadas × añadidas que esto un bloque se deja como está (el mismo tope que la web).
const maxPairs = 1_000_000

// hunkLine es una línea de un tramo, sin su signo; after son sus avisos «\ No newline at end of file».
type hunkLine struct {
	kind  byte // ' ', '-', '+'
	text  string
	after []string
}

type hunk struct {
	oldStart, newStart int // la primera línea de cada lado, o la que vendría si el tramo no tiene ninguna
	section            string
	lines              []hunkLine
}

// Trim recorta el diff unificado de un archivo. Con ignoreSpace, cada línea quitada y añadida que solo difieren en espacios
// quedan como una sin cambios, con el texto nuevo, y hidden dice cuántas fueron. context es cuántas líneas sin cambios quedan
// alrededor de cada cambio, de 0 a FullContext (otro valor es FullContext). Las cabeceras @@ se rehacen y un tramo sin cambios
// se quita: si no queda ninguno, out va vacío. Lo que no se entiende entero (un diff cortado) vuelve tal cual, con hidden 0.
func Trim(diff string, ignoreSpace bool, context int) (out string, hidden int) {
	if context < 0 || context > FullContext {
		context = FullContext
	}
	if !ignoreSpace && context == FullContext {
		return diff, 0
	}
	rows := strings.Split(strings.TrimSuffix(diff, "\n"), "\n")
	first := slices.IndexFunc(rows, func(l string) bool { return strings.HasPrefix(l, "@@ -") })
	if first < 0 {
		return diff, 0
	}
	var body []string
	for i := first; i < len(rows); {
		h, next, ok := readHunk(rows, i)
		if !ok {
			return diff, 0
		}
		i = next
		if ignoreSpace {
			var n int
			h.lines, n = hideSpace(h.lines)
			hidden += n
		}
		body = h.write(body, context)
	}
	if hidden == 0 && context == FullContext {
		return diff, 0
	}
	if len(body) == 0 {
		return "", hidden
	}
	out = strings.Join(slices.Concat(rows[:first], body), "\n")
	if strings.HasSuffix(diff, "\n") {
		out += "\n"
	}
	return out, hidden
}

// readHunk lee el tramo que empieza en rows[at]; ok false: no trae las líneas que anuncia su cabecera, o le sigue algo que no
// es otro tramo.
func readHunk(rows []string, at int) (h hunk, next int, ok bool) {
	head := strings.TrimSuffix(rows[at], "\r")
	oldStart, oldLeft, newStart, newLeft, ok := header(head)
	if !ok {
		return h, 0, false
	}
	if oldLeft == 0 {
		oldStart++
	}
	if newLeft == 0 {
		newStart++
	}
	_, section, _ := strings.Cut(strings.TrimPrefix(head, "@@ -"), " @@")
	h = hunk{oldStart: oldStart, newStart: newStart, section: section}
	for next = at + 1; next < len(rows); next++ {
		l := rows[next]
		if strings.HasPrefix(l, `\`) {
			if len(h.lines) == 0 {
				return h, 0, false
			}
			last := &h.lines[len(h.lines)-1]
			last.after = append(last.after, l)
			continue
		}
		if oldLeft == 0 && newLeft == 0 {
			break
		}
		kind := byte(' ') // una línea de contexto vacía puede venir sin su espacio
		if l != "" {
			kind, l = l[0], l[1:]
		}
		switch kind {
		case ' ':
			oldLeft, newLeft = oldLeft-1, newLeft-1
		case '-':
			oldLeft--
		case '+':
			newLeft--
		default:
			return h, 0, false
		}
		if oldLeft < 0 || newLeft < 0 {
			return h, 0, false
		}
		h.lines = append(h.lines, hunkLine{kind: kind, text: l})
	}
	complete := oldLeft == 0 && newLeft == 0 && (next == len(rows) || strings.HasPrefix(rows[next], "@@ -"))
	return h, next, complete
}

// hideSpace convierte en una línea sin cambios cada pareja de un bloque (quitadas y luego añadidas) que solo difiere en
// espacios, y dice cuántas fueron.
func hideSpace(lines []hunkLine) (out []hunkLine, hidden int) {
	for i := 0; i < len(lines); {
		if lines[i].kind == ' ' {
			out = append(out, lines[i])
			i++
			continue
		}
		start := i
		for i < len(lines) && lines[i].kind == '-' {
			i++
		}
		mid := i
		for i < len(lines) && lines[i].kind == '+' {
			i++
		}
		removed, added := lines[start:mid], lines[mid:i]
		r, a := 0, 0
		for _, p := range samePairs(removed, added) {
			out = append(out, removed[r:p[0]]...)
			out = append(out, added[a:p[1]]...)
			out = append(out, hunkLine{kind: ' ', text: added[p[1]].text})
			r, a = p[0]+1, p[1]+1
			hidden++
		}
		out = append(out, removed[r:]...)
		out = append(out, added[a:]...)
	}
	return out, hidden
}

// samePairs empareja las líneas de un bloque por la subsecuencia común más larga de su texto sin espacios.
func samePairs(removed, added []hunkLine) (out [][2]int) {
	n, m := len(removed), len(added)
	if n == 0 || m == 0 || n > maxPairs/m {
		return nil
	}
	a, b := bare(removed), bare(added)
	t := make([]int32, (n+1)*(m+1))
	at := func(i, j int) int { return i*(m+1) + j }
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				t[at(i, j)] = t[at(i+1, j+1)] + 1
			} else {
				t[at(i, j)] = max(t[at(i+1, j)], t[at(i, j+1)])
			}
		}
	}
	for i, j := 0, 0; i < n && j < m; {
		switch {
		case a[i] == b[j]:
			out = append(out, [2]int{i, j})
			i, j = i+1, j+1
		case t[at(i+1, j)] >= t[at(i, j+1)]:
			i++
		default:
			j++
		}
	}
	return out
}

// bare es el texto de cada línea sin espacios. Solo los ASCII, como `git diff -w`: uno de no separación o invisible sí es un
// cambio, y quien revisa tiene que verlo.
func bare(lines []hunkLine) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = strings.Join(strings.FieldsFunc(l.text, func(r rune) bool { return strings.ContainsRune(" \t\r\n\v\f", r) }), "")
	}
	return out
}

// write añade a out lo que queda del tramo: cada cambio con context líneas a cada lado, partido donde sobra más.
func (h hunk) write(out []string, context int) []string {
	keep := make([]bool, len(h.lines))
	for i, l := range h.lines {
		if l.kind == ' ' {
			continue
		}
		for k := max(0, i-context); k < min(len(h.lines), i+context+1); k++ {
			keep[k] = true
		}
	}
	oldN, newN := h.oldStart, h.newStart
	for i := 0; i < len(h.lines); {
		if !keep[i] { // solo se caen líneas sin cambios: avanzan los dos lados
			oldN, newN, i = oldN+1, newN+1, i+1
			continue
		}
		j, oldLen, newLen := i, 0, 0
		for ; j < len(h.lines) && keep[j]; j++ {
			if h.lines[j].kind != '+' {
				oldLen++
			}
			if h.lines[j].kind != '-' {
				newLen++
			}
		}
		out = append(out, "@@ -"+span(oldN, oldLen)+" +"+span(newN, newLen)+" @@"+h.section)
		for _, l := range h.lines[i:j] {
			out = append(out, string(l.kind)+l.text)
			out = append(out, l.after...)
		}
		oldN, newN, i = oldN+oldLen, newN+newLen, j
	}
	return out
}

// span escribe «inicio,largo» como git: un tramo vacío se ancla en la línea anterior.
func span(start, n int) string {
	switch n {
	case 0:
		return strconv.Itoa(max(0, start-1)) + ",0"
	case 1:
		return strconv.Itoa(start)
	}
	return strconv.Itoa(start) + "," + strconv.Itoa(n)
}
