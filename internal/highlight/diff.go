package highlight

// El color de un diff no viaja como HTML: por cada línea sale una lista de tramos «largo + clase» que la isla convierte en
// nodos de texto. Lo que escribió otra persona no puede convertirse en etiquetas.

import (
	"context"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/alecthomas/chroma/v2"

	"jighub/internal/pintor"
)

const (
	// MaxDiffBytes es el diff más grande de un archivo que se colorea; por encima sale sin color.
	MaxDiffBytes = 256 << 10
	// maxDiffTime es lo que puede tardar el color de un archivo; pasado, sale sin color.
	maxDiffTime = 500 * time.Millisecond
	// maxDiffLine es hasta dónde pinta la isla una línea (TOPE_LINEA en web/src/islands/diff.jsx), en unidades UTF-16.
	maxDiffLine = 2000
)

type diffNames struct{ Name, OldName string }

// diffPaint es lo que sale de colorear. Lo que faltó por hueco no se recuerda, y lo que faltó por tiempo, solo SlowKept.
type diffPaint struct {
	Lines      []string
	Busy, Slow bool
}

// Degraded dice que este resultado no se debe guardar para otras veces.
func (p diffPaint) Degraded() bool { return p.Busy }

// Lasts es cuánto se puede guardar; 0, sin plazo.
func (p diffPaint) Lasts() time.Duration {
	if p.Slow {
		return SlowKept
	}
	return 0
}

func init() {
	pintor.Register("hl.diff", func(src []byte, n diffNames) (diffPaint, error) {
		return diffHere(context.Background(), n, string(src)), nil
	})
}

// Diff colorea el diff unificado de un archivo. Devuelve una cadena por cada línea de strings.Split(diff, "\n"): tramos
// seguidos «largo» (en unidades UTF-16, como cuenta JavaScript) y, si se colorea, su clase sin el prefijo (`2k1 4s` son dos
// de clave, uno sin color y cuatro de cadena). Las cabeceras y las líneas sin color salen vacías. nil si no se coloreó nada:
// lenguaje desconocido, archivo demasiado grande, sin hueco o sin tiempo. oldName es el nombre antes de un renombre.
func Diff(ctx context.Context, name, oldName, diff string) []string {
	if len(diff) > MaxDiffBytes || diff == "" {
		return nil
	}
	if oldName == "" { // en un renombre la cabecera «--- a/…» lleva el nombre de antes
		oldName = name
		if head, _, _ := strings.Cut(diff, "\n"); strings.HasPrefix(head, "--- a/") {
			oldName = strings.TrimSuffix(head[len("--- a/"):], "\r")
		}
	}
	n := diffNames{path.Base(name), path.Base(oldName)}
	if !pintor.Active() {
		return diffHere(ctx, n, diff).Lines
	}
	out, err := pintor.Do(ctx, "hl.diff", []byte(diff), n, func() (diffPaint, error) { return diffHere(ctx, n, diff), nil })
	if err != nil {
		return nil
	}
	return out.Lines
}

// side es un lado de un tramo del diff: las líneas tal como estaban y en qué línea del diff va cada una (-1: no se usa,
// el contexto del lado viejo ya sale coloreado por el nuevo).
type side struct {
	lines []string
	at    []int
}

func (s *side) add(line string, at int) {
	s.lines = append(s.lines, strings.ReplaceAll(strings.TrimSuffix(line, "\r"), "\r", " "))
	s.at = append(s.at, at)
}

func diffHere(ctx context.Context, n diffNames, diff string) diffPaint {
	lines := strings.Split(diff, "\n")
	newLexer, oldLexer := lexerPorNombre(n.Name), lexerPorNombre(n.OldName)
	// Un guion sin extensión se reconoce por su primera línea, si el diff empieza por ella («---», «+++», «@@», línea).
	if newLexer == nil && oldLexer == nil && len(lines) > 3 && (strings.Contains(lines[2], " +1,") || strings.Contains(lines[2], " +1 @@")) && lines[3] != "" {
		if l := lexerPorShebang(lines[3][1:]); l != nil {
			newLexer, oldLexer = l, l
		}
	}
	if newLexer == nil && oldLexer == nil {
		return diffPaint{}
	}
	release, ok := slots.Acquire(ctx)
	if !ok {
		return diffPaint{Busy: true}
	}
	// Como en tokenise: el lexer corre aparte porque un solo paso suyo no se puede interrumpir.
	deadline := time.Now().Add(maxDiffTime)
	done := make(chan []string, 1)
	go func() {
		defer release()
		var out []string
		defer func() {
			if recover() != nil {
				out = nil
			}
			done <- out
		}()
		out = colourDiff(newLexer, oldLexer, lines, deadline)
	}()
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case out := <-done:
		if out != nil {
			return diffPaint{Lines: out}
		}
	case <-timer.C:
		pintor.Abandoned()
	}
	// Sin líneas: o no dio tiempo o no hay nada que colorear en este texto, que no cambia.
	return diffPaint{Slow: !time.Now().Before(deadline)}
}

// colourDiff colorea cada tramo (@@) por separado: el lado nuevo (contexto y añadidas) y el viejo (contexto y quitadas)
// son cada uno un trozo seguido del archivo. Un comentario o una cadena que empiece antes del tramo no se ve como tal.
func colourDiff(newLexer, oldLexer chroma.Lexer, lines []string, deadline time.Time) []string {
	out := make([]string, len(lines))
	painted := false
	var oldSide, newSide side
	removed := false
	flush := func() bool {
		if newLexer != nil && len(newSide.lines) > 0 {
			ok, some := colourSide(newLexer, newSide, out, deadline)
			if !ok {
				return false
			}
			painted = painted || some
		}
		if oldLexer != nil && removed {
			ok, some := colourSide(oldLexer, oldSide, out, deadline)
			if !ok {
				return false
			}
			painted = painted || some
		}
		oldSide, newSide, removed = side{}, side{}, false
		return true
	}
	inHunk := false
	for i, l := range lines {
		if strings.HasPrefix(l, "@@") {
			if !flush() {
				return nil
			}
			inHunk = true
			continue
		}
		if !inHunk || l == "" || l[0] == '\\' {
			continue
		}
		switch l[0] {
		case '+':
			newSide.add(l[1:], i)
		case '-':
			oldSide.add(l[1:], i)
			removed = true
		case ' ':
			newSide.add(l[1:], i)
			oldSide.add(l[1:], -1)
		}
	}
	if !flush() || !painted {
		return nil
	}
	return out
}

// colourSide reparte los tramos de un lado en out. ok es falso si no llegó a tiempo o el lexer devolvió un texto que no es
// el que se le dio (entonces los largos no casarían); some dice si algo quedó con color.
func colourSide(lexer chroma.Lexer, s side, out []string, deadline time.Time) (ok, some bool) {
	text := strings.Join(s.lines, "\n")
	it, err := chroma.Coalesce(lexer).Tokenise(&chroma.TokeniseOptions{State: "root"}, text)
	if err != nil {
		return false, false
	}
	var line runs
	row, col := 0, 0 // línea del lado y bytes de ella ya cubiertos
	emit := func() {
		if at := s.at[row]; at >= 0 {
			out[at] = line.String()
			some = some || out[at] != ""
		}
		line = runs{}
	}
	for n, tok := 0, it(); tok != chroma.EOF; n, tok = n+1, it() {
		if n%64 == 0 && time.Now().After(deadline) {
			return false, false
		}
		cls := group(tok.Type)
		for i, p := range strings.Split(tok.Value, "\n") {
			if i > 0 {
				if col != len(s.lines[row]) {
					return false, false
				}
				emit()
				row, col = row+1, 0
			}
			if p == "" {
				continue
			}
			if row >= len(s.lines) || !strings.HasPrefix(s.lines[row][col:], p) {
				// El lexer puede añadir un salto final: lo que sobre tras la última línea no cuenta.
				return false, false
			}
			col += len(p)
			line.add(cls, p)
		}
		if row >= len(s.lines) {
			break
		}
	}
	if row < len(s.lines) {
		emit()
	}
	return true, some
}

// runs junta los tramos de una línea, hasta donde la isla la pinta.
type runs struct {
	b     strings.Builder
	cls   string
	n     int // largo del tramo abierto
	total int
	end   int // largo de b tras el último tramo con color: la cola sin color no se manda
}

func (r *runs) add(cls, text string) {
	size := 0
	for _, c := range text {
		size += utf16.RuneLen(c)
	}
	if size = min(size, maxDiffLine-r.total); size <= 0 {
		return
	}
	r.total += size
	if cls != r.cls {
		r.close()
		r.cls = cls
	}
	r.n += size
}

func (r *runs) close() {
	if r.n == 0 {
		return
	}
	r.b.WriteString(strconv.Itoa(r.n))
	r.b.WriteString(r.cls)
	if r.cls == "" {
		r.b.WriteByte(' ')
	} else {
		r.end = r.b.Len()
	}
	r.n = 0
}

func (r *runs) String() string {
	r.close()
	return r.b.String()[:r.end]
}

// group reduce la clase de chroma a las ocho que tienen color propio (web/src/css/codigo.css): menos bytes y menos nodos.
func group(t chroma.TokenType) string {
	switch c := shortClass(t); c {
	case "k", "kc", "kd", "kn", "kp", "kr", "kt", "ow":
		switch c {
		case "kc":
			return "m"
		case "kt":
			return "kt"
		}
		return "k"
	case "m", "mb", "mf", "mh", "mi", "il", "mo", "no":
		return "m"
	case "nc", "nn":
		return "kt"
	case "nf", "fm", "nd", "nl":
		return "nf"
	case "nb", "bp", "nt", "na", "ne", "ni", "nx", "py":
		return "nb"
	case "s", "sa", "sb", "sc", "dl", "sd", "s2", "se", "sh", "si", "sx", "sr", "s1", "ss":
		return "s"
	case "c", "ch", "cm", "cp", "cpf", "c1", "cs":
		return "c"
	case "o":
		return "o"
	}
	return ""
}
