package histlineas

// La columna de autoría que sigue el código movido (docs/diseno/HISTORIA-DE-LINEAS.md). jig atribuye un bloque movido al cambio
// que lo movió; aquí, si ese cambio quitó el mismo texto de otro sitio, las líneas pasan a quien las había escrito allí. Valen las
// mismas reglas que en la historia de unas líneas: coincidencia exacta, seguida y con al menos minMoved letras o números.

import (
	"context"
	"slices"
	"strings"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/tope"
)

const (
	// maxMoveTxs es cuántos cambios se deshacen en un archivo, del más nuevo al más viejo; maxMoveDiffs, cuántos diffs se miran.
	maxMoveTxs   = 12
	maxMoveDiffs = 60
	moveTime     = 5 * time.Second
	// moveKept es lo que se guarda lo que el plazo dejó a medias. Los diffs ya leídos quedan en la base, así que la vez
	// siguiente llega más lejos.
	moveKept = 30 * time.Second
	// moveWork acota las comparaciones de líneas: con muchas líneas iguales, buscar el tramo más largo se dispara.
	moveWork = 4_000_000

	// MoveMemory es lo que se aparta mientras se sigue: los diffs mirados y el índice de sus líneas.
	MoveMemory = 48 << 20
)

// MoveGate reparte los cálculos a la vez: cada uno son muchas peticiones seguidas a jig.
var MoveGate = tope.New(4, 2, 3*time.Second)

// MoveSource es lo que se lee de jig (*jigd.Client).
type MoveSource interface {
	DiffPath(ctx context.Context, project string, tx any, path string) (jigd.Diff, error)
	DiffStat(ctx context.Context, project string, tx uint64) (jigd.Diff, error)
	Blame(ctx context.Context, project, path string, tx uint64) (jigd.BlameResult, error)
}

// MoveInput es la autoría de una versión de un archivo.
type MoveInput struct {
	Path    string
	Renamed []string // nombres anteriores del archivo
	Lines   []string // el contenido, una entrada por línea de LineTx
	LineTx  []uint64
	// Reverted dice qué cambio revirtió tx, o 0 si no es una reversión (reversiones.go); nil: se quedan como las da jig.
	Reverted func(ctx context.Context, tx uint64) (uint64, error)
}

// Origin dice de dónde vino una línea movida.
type Origin struct {
	By   uint64 // el cambio más nuevo que la movió; 0: no se movió
	Path string // el primer sitio donde estuvo, y su línea allí
	Line int
	// Undid: la línea no se movió, la devolvió la reversión By del cambio Undid.
	Undid uint64
}

// MoveResult es la autoría después de seguir lo movido.
type MoveResult struct {
	LineTx []uint64
	From   []Origin // una por línea
	// Info trae agente, motivo y hora de los cambios a los que se llegó.
	Info map[uint64]jigd.BlameRange
	Cut  bool // se acabó el plazo antes de seguirlo todo
}

// Lasts es cuánto se puede guardar; 0, sin plazo.
func (r MoveResult) Lasts() time.Duration {
	if r.Cut {
		return moveKept
	}
	return 0
}

// Any dice si alguna línea venía de otro sitio.
func (r MoveResult) Any() bool {
	return slices.ContainsFunc(r.From, func(o Origin) bool { return o.By > 0 })
}

type moveKey struct {
	tx   uint64
	path string
}

// source son las líneas del diff de un archivo en un cambio y cómo se llamaba antes de él.
type source struct {
	prior string
	lines []line
}

// FollowMoves pasa las líneas que un cambio movió tal cual a quien las escribió donde estaban, también si se movieron varias
// veces; y las que una reversión devolvió, a quien las había escrito antes de lo revertido. Lo que no se puede seguir se queda
// como lo dio jig. Si se acaba el plazo o el tope, devuelve lo seguido hasta ahí; con Cut si fue el plazo. El tronco lo pone ctx.
func FollowMoves(ctx context.Context, src MoveSource, project string, in MoveInput) (MoveResult, error) {
	out := MoveResult{LineTx: slices.Clone(in.LineTx), From: make([]Origin, len(in.LineTx)), Info: map[uint64]jigd.BlameRange{}}
	text := make([]string, len(in.Lines))
	for i, l := range in.Lines {
		text[i] = strings.TrimSuffix(l, "\r")
	}
	pending := map[moveKey][]int{}
	names := map[string][]string{in.Path: append([]string{in.Path}, in.Renamed...)}
	for i, tx := range out.LineTx {
		if tx > 1 && i < len(text) {
			pending[moveKey{tx, in.Path}] = append(pending[moveKey{tx, in.Path}], i)
		}
	}
	bounded, cancel := context.WithTimeout(ctx, moveTime)
	defer cancel()
	s := &follow{src: src, project: project, stats: map[uint64][]jigd.FileDiff{}, blames: map[moveKey]jigd.BlameResult{}}
	for n := 0; len(pending) > 0 && n < maxMoveTxs && s.looked < maxMoveDiffs && s.work < moveWork; {
		var k moveKey
		for c := range pending {
			if c.tx > k.tx || (c.tx == k.tx && c.path < k.path) {
				k = c
			}
		}
		idx := pending[k]
		delete(pending, k)
		slices.Sort(idx)
		var undid uint64
		var err error
		if in.Reverted != nil {
			undid, err = in.Reverted(bounded, k.tx)
		}
		// Lo movido se busca en el propio cambio y solo si dice bastante; lo devuelto, en lo que quitó el cambio revertido.
		segments, before := worthy(idx, text), k.tx
		if undid > 0 && undid < k.tx {
			segments, before = runs(idx), undid
		} else {
			undid = 0
		}
		if err == nil && len(segments) == 0 {
			continue
		}
		n++
		var from map[int]place
		switch {
		case err != nil: // no se supo si era una reversión: abajo
		case undid > 0:
			from, err = s.restored(bounded, undid, names[k.path], segments, text)
		default:
			from, err = s.origins(bounded, k, names[k.path], segments, text)
		}
		if err == nil {
			err = s.assign(bounded, k, before, undid, from, &out, pending, names)
		}
		if err != nil {
			if bounded.Err() != nil && ctx.Err() == nil { // se acabó el plazo: vale lo seguido
				out.Cut = true
				break
			}
			return MoveResult{}, err
		}
	}
	return out, nil
}

type follow struct {
	src     MoveSource
	project string
	looked  int
	work    int
	stats   map[uint64][]jigd.FileDiff
	blames  map[moveKey]jigd.BlameResult
}

// runs parte los índices en tramos seguidos.
func runs(idx []int) (out [][]int) {
	for i := 0; i < len(idx); {
		j := i
		for j < len(idx) && idx[j] == idx[i]+(j-i) {
			j++
		}
		out = append(out, idx[i:j])
		i = j
	}
	return out
}

// worthy deja los tramos seguidos que dicen bastante como para buscarlos.
func worthy(idx []int, text []string) (out [][]int) {
	for _, seg := range runs(idx) {
		n := 0
		for _, i := range seg {
			n += words(text[i])
		}
		if n >= minMoved {
			out = append(out, seg)
		}
	}
	return out
}

// restored dice, para las líneas de una reversión, dónde estaban antes de lo revertido: en lo que el cambio undid quitó. Aquí
// no hace falta un mínimo de letras: una reversión devuelve exactamente eso.
func (s *follow) restored(ctx context.Context, undid uint64, names []string, segments [][]int, text []string) (map[int]place, error) {
	own, _, found, err := s.ownFile(ctx, undid, names)
	if err != nil || !found {
		return nil, err
	}
	var old []line
	starts := map[string][]int{}
	for _, l := range own.lines {
		if l.kind != '-' {
			continue
		}
		l.text = strings.TrimSuffix(l.text, "\r")
		starts[l.text] = append(starts[l.text], len(old))
		old = append(old, l)
	}
	from := map[int]place{}
	for _, seg := range segments {
		for i := 0; i < len(seg) && s.work < moveWork; {
			best, at := 0, 0
			for _, j := range starts[text[seg[i]]] {
				n := 0
				for i+n < len(seg) && j+n < len(old) && old[j+n].old == old[j].old+n && old[j+n].text == text[seg[i+n]] {
					n++
				}
				s.work += n + 1
				if n > best {
					best, at = n, j
				}
				if s.work >= moveWork {
					break
				}
			}
			if best == 0 {
				i++
				continue
			}
			for n := range best {
				from[seg[i+n]] = place{own.prior, old[at].old + n}
			}
			i += best
		}
	}
	return from, nil
}

type place struct {
	path string
	line int // en el lado anterior al cambio
}

// origins dice, para las líneas de segments, de qué sitio las trajo el cambio k.tx: primero del propio archivo y después de los
// que perdieron líneas en él, los borrados delante.
func (s *follow) origins(ctx context.Context, k moveKey, names []string, segments [][]int, text []string) (map[int]place, error) {
	others, err := s.changed(ctx, k.tx)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(others, func(f jigd.FileDiff) bool { return f.Removed > 0 }) { // nada quitado: nada que mover
		return nil, nil
	}
	own, ownName, found, err := s.ownFile(ctx, k.tx, names)
	if err != nil || !found {
		return nil, err
	}
	from := map[int]place{}
	var left [][]int
	for _, seg := range segments {
		s.match(own, seg, text, from)
		left = append(left, unplaced(seg, text, from)...)
	}
	tried := 0
	for _, f := range others {
		if len(left) == 0 || tried >= maxMoveSources || s.looked >= maxMoveDiffs || s.work >= moveWork {
			break
		}
		if f.Path == ownName || f.Binary || f.Removed == 0 {
			continue
		}
		tried++
		other, ok, err := s.file(ctx, k.tx, f.Path)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		var still [][]int
		for _, seg := range left {
			s.match(other, seg, text, from)
			still = append(still, unplaced(seg, text, from)...)
		}
		left = still
	}
	return from, nil
}

// unplaced son los trozos de seg que siguen sin origen y aún dicen bastante.
func unplaced(seg []int, text []string, from map[int]place) [][]int {
	var rest []int
	for _, i := range seg {
		if _, ok := from[i]; !ok {
			rest = append(rest, i)
		}
	}
	return worthy(rest, text)
}

// match busca en lo que el diff quitó los tramos seguidos de seg, el más largo primero desde cada línea. Las líneas que dicen
// algo tienen que haberse quitado; una llave o una línea en blanco pueden quedar como contexto.
func (s *follow) match(f source, seg []int, text []string, from map[int]place) {
	var old []line
	starts := map[string][]int{}
	for _, l := range f.lines {
		if l.kind == '+' {
			continue
		}
		l.text = strings.TrimSuffix(l.text, "\r")
		if l.kind == '-' && words(l.text) > 0 {
			starts[l.text] = append(starts[l.text], len(old))
		}
		old = append(old, l)
	}
	for i := 0; i < len(seg) && s.work < moveWork; {
		best, at, said := 0, 0, 0
		if words(text[seg[i]]) > 0 {
			for _, j := range starts[text[seg[i]]] {
				n, w := 0, 0
				for i+n < len(seg) && j+n < len(old) {
					l := old[j+n]
					if l.text != text[seg[i+n]] || l.old != old[j].old+n || (l.kind != '-' && words(l.text) > 0) {
						break
					}
					w += words(l.text)
					n++
				}
				s.work += n + 1
				if w > said {
					best, at, said = n, j, w
				}
				if s.work >= moveWork {
					break
				}
			}
		}
		if said < minMoved {
			i++
			continue
		}
		for n := range best {
			from[seg[i+n]] = place{f.prior, old[at].old + n}
		}
		i += best
	}
}

// ownFile es el diff del propio archivo en tx, con el nombre que tuviera allí; found es false si el cambio no lo tocó.
func (s *follow) ownFile(ctx context.Context, tx uint64, names []string) (source, string, bool, error) {
	for _, name := range names {
		if s.looked >= maxMoveDiffs {
			break
		}
		s.looked++
		d, err := s.src.DiffPath(ctx, s.project, tx, name)
		if err != nil {
			return source{}, "", false, err
		}
		f, found := fileOf(d, name)
		if !found {
			continue
		}
		if f.Binary {
			break
		}
		out := source{prior: name}
		if f.Op == "rename" && f.OldPath != "" {
			out.prior = f.OldPath
		}
		if f.Diff != "" && len(f.Diff) <= maxDiff {
			out.lines, _, _ = parse(f.Diff)
		}
		return out, name, true, nil
	}
	return source{}, "", false, nil
}

// changed son los archivos que tocó tx, los borrados delante.
func (s *follow) changed(ctx context.Context, tx uint64) ([]jigd.FileDiff, error) {
	if files, ok := s.stats[tx]; ok {
		return files, nil
	}
	all, err := s.src.DiffStat(ctx, s.project, tx)
	if err != nil {
		return nil, err
	}
	files := slices.Clone(all.Files)
	slices.SortStableFunc(files, func(a, b jigd.FileDiff) int {
		switch {
		case (a.Op == "delete") == (b.Op == "delete"):
			return 0
		case a.Op == "delete":
			return -1
		}
		return 1
	})
	s.stats[tx] = files
	return files, nil
}

// file es el diff de otro archivo en tx; ok es false si no se puede leer.
func (s *follow) file(ctx context.Context, tx uint64, path string) (source, bool, error) {
	s.looked++
	d, err := s.src.DiffPath(ctx, s.project, tx, path)
	if err != nil {
		return source{}, false, err
	}
	f, found := fileOf(d, path)
	if !found || f.Diff == "" || len(f.Diff) > maxDiff || f.Binary {
		return source{}, false, nil
	}
	lines, _, ok := parse(f.Diff)
	prior := f.Path
	if f.Op == "rename" && f.OldPath != "" {
		prior = f.OldPath
	}
	return source{prior: prior, lines: lines}, ok, nil
}

// assign pasa cada línea con origen a quien la escribió allí antes del cambio before y la deja pendiente por si ese también la
// movió. before es k.tx, o el cambio que k.tx revirtió (undid).
func (s *follow) assign(ctx context.Context, k moveKey, before, undid uint64, from map[int]place, out *MoveResult, pending map[moveKey][]int, names map[string][]string) error {
	paths := map[string]bool{}
	for _, p := range from {
		paths[p.path] = true
	}
	for path := range paths {
		key := moveKey{before - 1, path}
		br, ok := s.blames[key]
		if !ok {
			var err error
			br, err = s.src.Blame(ctx, s.project, path, before-1)
			if jigd.IsUnsupportedFile(err) || jigd.IsNotFound(err) {
				continue
			}
			if err != nil {
				return err
			}
			s.blames[key] = br
		}
		for i, p := range from {
			if p.path != path {
				continue
			}
			for _, r := range br.Ranges {
				if r.Tx == nil || p.line < r.From || p.line > r.To {
					continue
				}
				older := *r.Tx
				if older == 0 || older >= before {
					break
				}
				out.Info[older] = r
				out.LineTx[i] = older
				if out.From[i].By == 0 {
					out.From[i].By, out.From[i].Undid = k.tx, undid
				}
				out.From[i].Path, out.From[i].Line = p.path, p.line
				names[path] = append([]string{path}, br.RenamedFrom...)
				pending[moveKey{older, path}] = append(pending[moveKey{older, path}], i)
				break
			}
		}
	}
	return nil
}
