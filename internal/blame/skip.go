package blame

// La autoría que salta los cambios de solo formato (docs/diseno/AUTORIA-SIN-FORMATO.md): el proyecto lista sus @N en IgnoreFile y
// las líneas que escribieron pasan a quien había escrito lo que dicen. A diferencia de `.git-blame-ignore-revs`, aquí una línea
// solo cambia de autor si lo que dice ya estaba, salvo espacios, saltos de línea, comillas, `;` y comas antes de cerrar: estar en
// la lista no basta para que un cambio de verdad pase por de otra persona.

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"jighub/internal/jigd"
	"jighub/internal/tope"
)

const (
	// IgnoreFile es la lista, dentro del proyecto: un `@N` por línea, con comentarios desde `#`. Se lee de la punta del tronco.
	IgnoreFile = ".jighub/autoria-ignorar"
	// MaxIgnoreBytes es la lista más grande que se lee; MaxIgnored, cuántos @N valen (los últimos del archivo).
	MaxIgnoreBytes = 64 << 10
	MaxIgnored     = 500
	// MaxSkipFile es el archivo más grande en el que se salta: el mismo que admite autoría.
	MaxSkipFile = maxBytes
	// SkipMemory es lo que se aparta mientras se salta: dos versiones, sus palabras y el diff entre ellas.
	SkipMemory = 64 << 20

	maxSkips      = 10      // cambios de la lista que se deshacen en un archivo, del más nuevo al más viejo
	maxSkipTokens = 400_000 // palabras y signos por versión
	maxOldNames   = 5
	skipTime      = 8 * time.Second
)

// SkipGate reparte los cálculos a la vez: cada uno son varias peticiones seguidas a jig.
var SkipGate = tope.New(4, 2, 3*time.Second)

// SkipSource es lo que se lee de jig (*jigd.Client).
type SkipSource interface {
	Blame(ctx context.Context, project, path string, tx uint64) (jigd.BlameResult, error)
	ReadFile(ctx context.Context, project string, tx uint64, path string, maxBytes int64) ([]byte, jigd.CatInfo, error)
	DiffPath(ctx context.Context, project string, tx any, path string) (jigd.Diff, error)
}

// ParseIgnore lee la lista. Lo que no es un `@N` (o un número) se pasa por alto.
func ParseIgnore(data []byte) map[uint64]bool {
	out := map[uint64]bool{}
	lines := strings.Split(string(data), "\n")
	for i := len(lines) - 1; i >= 0 && len(out) < MaxIgnored; i-- {
		line, _, _ := strings.Cut(lines[i], "#")
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if n, err := strconv.ParseUint(strings.TrimPrefix(f[0], "@"), 10, 64); err == nil && n > 0 {
			out[n] = true
		}
	}
	return out
}

// ReadIgnored lee la lista tal como está en @tip (0 es la punta). Sin archivo, está vacía.
func ReadIgnored(ctx context.Context, src SkipSource, project string, tip uint64) (map[uint64]bool, error) {
	data, _, err := src.ReadFile(ctx, project, tip, IgnoreFile, MaxIgnoreBytes)
	if jigd.IsNotFound(err) {
		return map[uint64]bool{}, nil
	}
	if err != nil {
		return nil, err
	}
	return ParseIgnore(data), nil
}

// SkipInput es la autoría de una versión de un archivo, tal como la da jig.
type SkipInput struct {
	Path    string
	Renamed []string // nombres anteriores del archivo
	Data    []byte   // el contenido de la versión que se mira
	LineTx  []uint64 // un @N por línea de Data
	Ignored map[uint64]bool
	// View cuenta las líneas como las pinta la web (un "\r" suelto también parte); si no, como las cuenta jig.
	View bool
}

// Skipped es la autoría después de saltar.
type Skipped struct {
	LineTx []uint64
	// Skipped dice, por línea, el @N más nuevo que se saltó; 0 si la línea es de quien decía jig.
	Skipped []uint64
	// Info trae agente, motivo y hora de los cambios a los que se llegó saltando.
	Info map[uint64]jigd.BlameRange
	// Txs son los cambios que se saltaron en alguna línea; Kept, los de la lista que siguen teniendo alguna.
	Txs, Kept []uint64
}

// Touches dice si alguna línea es de un cambio de la lista: si no, no hay nada que calcular.
func Touches(lineTx []uint64, ignored map[uint64]bool) []uint64 {
	seen := map[uint64]bool{}
	for _, tx := range lineTx {
		if ignored[tx] {
			seen[tx] = true
		}
	}
	return newestFirst(seen)
}

func newestFirst(set map[uint64]bool) []uint64 {
	out := slices.Sorted(maps.Keys(set))
	slices.Reverse(out)
	return out
}

// version es el archivo en un @N.
type version struct {
	path  string
	lines []string
}

// mark es una línea de la vista y dónde está en la versión hasta la que se ha retrocedido.
type mark struct {
	line int
	in   *version
	at   int
}

// Skip pasa las líneas de los cambios de la lista a quien escribió antes lo que dicen. Lo que no se puede seguir (el cambio creó
// el archivo, la línea dice algo nuevo, una versión no se puede leer) se queda con el cambio de la lista. El tronco lo pone ctx.
func Skip(ctx context.Context, src SkipSource, project string, in SkipInput) (Skipped, error) {
	out := Skipped{LineTx: slices.Clone(in.LineTx), Skipped: make([]uint64, len(in.LineTx)), Info: map[uint64]jigd.BlameRange{}}
	start := &version{path: in.Path, lines: splitLines(in.Data, in.View)}
	pending := map[uint64][]mark{}
	for i, tx := range out.LineTx {
		if in.Ignored[tx] && i < len(start.lines) {
			pending[tx] = append(pending[tx], mark{line: i, in: start, at: i})
		}
	}
	ctx, cancel := context.WithTimeout(ctx, skipTime)
	defer cancel()
	done := map[uint64]bool{}
	for n := 0; len(pending) > 0 && n < maxSkips; n++ {
		tx := slices.Max(slices.Collect(maps.Keys(pending)))
		marks := pending[tx]
		delete(pending, tx)
		if tx <= 1 {
			continue
		}
		names := []string{marks[0].in.path}
		for _, name := range append([]string{in.Path}, in.Renamed...) {
			if len(names) <= maxOldNames && !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
		path, before, ok, err := nameBefore(ctx, src, project, tx, names)
		if err != nil {
			return Skipped{}, err
		}
		if !ok {
			continue
		}
		data, ok, err := textAt(ctx, src, project, tx, path)
		if err != nil {
			return Skipped{}, err
		}
		if !ok {
			continue
		}
		oldData, ok, err := textAt(ctx, src, project, tx-1, before)
		if err != nil {
			return Skipped{}, err
		}
		if !ok {
			continue
		}
		br, err := src.Blame(ctx, project, before, tx-1)
		if err != nil {
			if jigd.IsUnsupportedFile(err) || jigd.IsNotFound(err) {
				continue
			}
			return Skipped{}, err
		}
		oldTx := make([]uint64, br.Lines)
		for _, r := range br.Ranges {
			if r.Tx == nil {
				continue
			}
			out.Info[*r.Tx] = r
			for l := max(r.From, 1); l <= r.To && l <= br.Lines; l++ {
				oldTx[l-1] = *r.Tx
			}
		}
		if in.View {
			oldTx = Realign(oldTx, oldData)
		}
		prev := &version{path: before, lines: splitLines(oldData, in.View)}
		cur := splitLines(data, in.View)
		origin, err := formatOrigins(ctx, prev.lines, cur)
		if err != nil {
			return Skipped{}, err
		}
		where := map[*version][]int{} // de cada línea de una versión posterior, cuál es en la de @tx
		for _, m := range marks {
			at, ok := where[m.in]
			if !ok {
				if at, err = sameLines(ctx, cur, m.in.lines); err != nil {
					return Skipped{}, err
				}
				where[m.in] = at
			}
			j := at[m.at]
			if j < 0 {
				continue
			}
			k := origin[j]
			if k < 0 || k >= len(oldTx) || oldTx[k] == 0 || oldTx[k] >= tx {
				continue
			}
			older := oldTx[k]
			out.LineTx[m.line] = older
			if out.Skipped[m.line] == 0 {
				out.Skipped[m.line] = tx
			}
			done[tx] = true
			if in.Ignored[older] {
				pending[older] = append(pending[older], mark{line: m.line, in: prev, at: k})
			}
		}
	}
	out.Txs, out.Kept = newestFirst(done), Touches(out.LineTx, in.Ignored)
	return out, nil
}

// nameBefore dice cómo se llamaba en @tx el archivo (uno de names) y cómo antes de ese cambio; ok es false si lo creó o si no lo
// tocó con ninguno de esos nombres.
func nameBefore(ctx context.Context, src SkipSource, project string, tx uint64, names []string) (path, before string, ok bool, err error) {
	for _, name := range names {
		d, err := src.DiffPath(ctx, project, tx, name)
		if err != nil {
			return "", "", false, err
		}
		for _, f := range d.Files {
			switch {
			case f.Path != name:
				continue
			case f.Op == "add" || f.Op == "delete" || f.Binary:
				return "", "", false, nil
			case f.Op == "rename" && f.OldPath != "":
				return name, f.OldPath, true, nil
			}
			return name, name, true, nil
		}
	}
	return "", "", false, nil
}

// textAt lee un archivo de texto de una versión; ok es false si no se puede seguir en él.
func textAt(ctx context.Context, src SkipSource, project string, tx uint64, path string) ([]byte, bool, error) {
	data, info, err := src.ReadFile(ctx, project, tx, path, MaxSkipFile)
	var big *jigd.ContentTooLarge
	switch {
	case errors.As(err, &big), jigd.IsNotFound(err), jigd.IsUnsupportedFile(err):
		return nil, false, nil
	case err != nil:
		return nil, false, err
	}
	return data, info.Target == "" && utf8.Valid(data) && bytes.IndexByte(data, 0) < 0, nil
}

func splitLines(data []byte, view bool) []string {
	t := string(data)
	if view {
		t = strings.ReplaceAll(strings.ReplaceAll(t, "\r\n", "\n"), "\r", "\n")
	}
	return strings.Split(strings.TrimSuffix(t, "\n"), "\n")
}

// sameLines dice, por cada línea de later, cuál es la misma de base (-1 si no está).
func sameLines(ctx context.Context, base, later []string) ([]int, error) {
	ids := map[string]int32{}
	of := func(lines []string) []int32 {
		out := make([]int32, len(lines))
		for i, l := range lines {
			id, ok := ids[l]
			if !ok {
				id = int32(len(ids))
				ids[l] = id
			}
			out[i] = id
		}
		return out
	}
	return Match(ctx, of(base), of(later))
}

// words son las palabras y signos de un archivo seguidos, sin lo que un formateador pone y quita: espacios, saltos de línea, `;`,
// la coma de antes de cerrar y el tipo de comillas. ids[from[i]:from[i+1]] son los de la línea i. ok es false si son demasiados.
func words(lines []string, known map[string]int32) (ids []int32, from []int, ok bool) {
	id := func(w string) int32 {
		n, seen := known[w]
		if !seen {
			n = int32(len(known))
			known[w] = n
		}
		return n
	}
	comma := id(",")
	word := func(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) }
	from = make([]int, 1, len(lines)+1)
	for _, line := range lines {
		for i := 0; i < len(line); {
			r, size := utf8.DecodeRuneInString(line[i:])
			end := i + size
			switch {
			case unicode.IsSpace(r) || r == ';':
			case word(r):
				for end < len(line) {
					next, n := utf8.DecodeRuneInString(line[end:])
					if !word(next) {
						break
					}
					end += n
				}
				ids = append(ids, id(line[i:end]))
			default:
				if (r == ')' || r == ']' || r == '}') && len(ids) > 0 && ids[len(ids)-1] == comma {
					ids = ids[:len(ids)-1]
					// la coma podía ser de una línea anterior: sus límites se corrigen
					for k := len(from) - 1; k >= 0 && from[k] > len(ids); k-- {
						from[k] = len(ids)
					}
				}
				w := line[i:end]
				if w == "'" {
					w = `"`
				}
				ids = append(ids, id(w))
			}
			i = end
		}
		from = append(from, len(ids))
		if len(ids) > maxSkipTokens {
			return nil, nil, false
		}
	}
	return ids, from, true
}

// formatOrigins dice, por cada línea de cur, de qué línea de old viene lo que dice (-1 si dice algo nuevo o no dice nada). Una
// línea viene de old si todas sus palabras estaban allí seguidas; una que solo cambió de sitio dentro del archivo, si había una
// igual que el cambio quitó.
func formatOrigins(ctx context.Context, old, cur []string) ([]int, error) {
	origin := make([]int, len(cur))
	for i := range origin {
		origin[i] = -1
	}
	known := map[string]int32{}
	a, aFrom, okA := words(old, known)
	b, bFrom, okB := words(cur, known)
	if !okA || !okB {
		return origin, nil
	}
	m, err := Match(ctx, a, b)
	if err != nil {
		return nil, err
	}
	lineOf := make([]int, len(a))
	for i := range old {
		for k := aFrom[i]; k < aFrom[i+1]; k++ {
			lineOf[k] = i
		}
	}
	for j := range cur {
		s, e := bFrom[j], bFrom[j+1]
		if s == e || m[s] < 0 {
			continue
		}
		together := true
		for k := s + 1; k < e && together; k++ {
			together = m[k] == m[s]+(k-s)
		}
		if together {
			origin[j] = lineOf[m[s]]
		}
	}
	// Reordenadas (los imports, sobre todo): entre lo que el cambio quitó, una línea idéntica de tres palabras o más. «Quitó» es
	// que ninguna línea ya ubicada se llevó nada de ella: el diff reparte palabras sueltas (`import`, comillas) entre las movidas.
	used := make([]bool, len(a))
	for j := range cur {
		if origin[j] >= 0 {
			for k := bFrom[j]; k < bFrom[j+1]; k++ {
				used[m[k]] = true
			}
		}
	}
	key := func(ids []int32) string {
		buf := make([]byte, 0, 4*len(ids))
		for _, id := range ids {
			buf = binary.LittleEndian.AppendUint32(buf, uint32(id))
		}
		return string(buf)
	}
	gone := map[string][]int{}
	for i := range old {
		if s, e := aFrom[i], aFrom[i+1]; e-s >= 3 && !slices.Contains(used[s:e], true) {
			k := key(a[s:e])
			gone[k] = append(gone[k], i)
		}
	}
	for j := range cur {
		if s, e := bFrom[j], bFrom[j+1]; origin[j] < 0 && e-s >= 3 {
			if k := key(b[s:e]); len(gone[k]) > 0 {
				origin[j], gone[k] = gone[k][0], gone[k][1:]
			}
		}
	}
	return origin, nil
}
