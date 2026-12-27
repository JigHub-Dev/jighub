package symbols

// Símbolos de un tronco que no es principal (docs/diseno/SIMBOLOS.md). El índice de la base cuelga de path_touch, que es el de
// principal, y el mismo @N en dos troncos son dos cambios: aquí el índice se hace a petición, leyendo de jig con `trunk`, y se
// guarda en memoria. Cada versión de archivo (tronco, ruta, último @N) se lee una vez; al avanzar el tronco solo se vuelve a
// listar el árbol y a leer lo que cambió. Con topes de carpetas, archivos, bytes y tiempo; lo que no entra se cuenta.

import (
	"container/list"
	"context"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"jighub/internal/ajeno"
	"jighub/internal/claves"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Topes del índice de un tronco.
const (
	// TrunkMaxDirs son las carpetas que se piden a jig para listar un árbol.
	TrunkMaxDirs = 800
	// TrunkMaxFiles y TrunkMaxBytes son lo que se indexa: los archivos de código, carpeta a carpeta (los de cada una antes que los
	// de sus subcarpetas), hasta llegar a uno de los dos.
	TrunkMaxFiles = 1500
	TrunkMaxBytes = 32 << 20
	// trunkCacheBytes es lo que ocupa como mucho lo guardado de todos los troncos; sale primero lo que hace más que no se usa.
	trunkCacheBytes = 64 << 20
	// trunkWhy son los @N distintos cuya ficha se pide a jig en una respuesta.
	trunkWhy = 20
)

// ErrTrunkBusy: otro está indexando ese tronco y no acabó a tiempo.
var ErrTrunkBusy = errors.New("symbols: el tronco se está indexando") // idioma: no (la web dice lo suyo)

type trunkFile struct {
	lang, skip string
	syms       []Symbol
	words      []string // ordenadas
}

func (f *trunkFile) cost() int {
	n := 200
	for _, s := range f.syms {
		n += 80 + len(s.Name) + len(s.Scope) + len(s.Sig)
	}
	for _, w := range f.words {
		n += 16 + len(w)
	}
	return n
}

type trunkPath struct {
	path string
	tx   uint64
	size int64
}

type trunkTree struct {
	files []trunkPath // por ruta
	over  int         // archivos de código vistos que quedaron fuera por los topes
	cut   bool        // quedaron carpetas sin abrir
}

func (t *trunkTree) cost() int {
	n := 100
	for _, f := range t.files {
		n += 48 + len(f.path)
	}
	return n
}

type trunkEntry struct {
	key   string
	value any
	cost  int
}

var trunkKept = struct {
	sync.Mutex
	byKey map[string]*list.Element
	order *list.List // lo más usado delante
	bytes int
	locks map[string]chan struct{}
}{byKey: map[string]*list.Element{}, order: list.New(), locks: map[string]chan struct{}{}}

func trunkGet(key string) (any, bool) {
	trunkKept.Lock()
	defer trunkKept.Unlock()
	e, ok := trunkKept.byKey[key]
	if !ok {
		return nil, false
	}
	trunkKept.order.MoveToFront(e)
	return e.Value.(*trunkEntry).value, true
}

func trunkPut(key string, value any, cost int) {
	cost += len(key)
	trunkKept.Lock()
	defer trunkKept.Unlock()
	if _, ok := trunkKept.byKey[key]; ok || cost > trunkCacheBytes/2 {
		return
	}
	trunkKept.byKey[key] = trunkKept.order.PushFront(&trunkEntry{key, value, cost})
	trunkKept.bytes += cost
	for trunkKept.bytes > trunkCacheBytes {
		last := trunkKept.order.Back()
		old := trunkKept.order.Remove(last).(*trunkEntry)
		delete(trunkKept.byKey, old.key)
		trunkKept.bytes -= old.cost
	}
}

// trunkLock deja que solo uno indexe cada tronco a la vez; los demás esperan lo que les dure el contexto.
func trunkLock(ctx context.Context, key string) (func(), error) {
	trunkKept.Lock()
	l := trunkKept.locks[key]
	if l == nil {
		l = make(chan struct{}, 1)
		trunkKept.locks[key] = l
	}
	trunkKept.Unlock()
	select {
	case l <- struct{}{}:
		return func() { <-l }, nil
	case <-ctx.Done():
		return nil, ErrTrunkBusy
	}
}

type indexedFile struct {
	trunkPath
	f *trunkFile
}

// TrunkIndex es el índice de un tronco en un @N. Lo que devuelve sirve a una petición.
type TrunkIndex struct {
	Trunk string
	Tx    uint64
	Cover Coverage
	// Partial: el árbol es tan grande que quedaron carpetas sin listar.
	Partial bool
	files   []indexedFile // por ruta
}

// Trunk devuelve el índice del tronco trunk en @tx, leyendo de jig lo que falte dentro de budget; lo que no dio tiempo queda en
// Cover.Missing y lo pone la petición siguiente. Quien llama ya comprobó que puede leer p y que el tronco existe.
func (s *Service) Trunk(ctx context.Context, p store.Project, trunk string, tx uint64, budget time.Duration) (*TrunkIndex, error) {
	ctx = jigd.WithTrunk(ctx, trunk)
	base := jigd.ProjectKey(p.ID, p.JigdProject, p.JigdCreatedMs) + "|" + trunk
	unlock, err := trunkLock(ctx, base)
	if err != nil {
		return nil, err
	}
	defer unlock()
	deadline := time.Now().Add(budget)
	tree, err := s.trunkTreeAt(ctx, p, base, tx)
	if err != nil {
		return nil, err
	}
	ix := &TrunkIndex{Trunk: trunk, Tx: tx, Partial: tree.cut, files: make([]indexedFile, 0, len(tree.files))}
	ix.Cover.Files, ix.Cover.Over = len(tree.files)+tree.over, tree.over
	for _, file := range tree.files {
		key := "f|" + base + "|" + file.path + "|" + strconv.FormatUint(file.tx, 10)
		var f *trunkFile
		if got, ok := trunkGet(key); ok {
			f = got.(*trunkFile)
		} else if time.Now().Before(deadline) && ctx.Err() == nil {
			if f, err = s.trunkRead(ctx, p, file); err != nil {
				if errors.Is(err, ajeno.ErrNoAnalizado) { // no se guarda: la petición siguiente lo reintenta
					ix.Cover.Skipped++
					continue
				}
				if ctx.Err() != nil {
					ix.Cover.Missing++
					continue
				}
				return nil, err
			}
			trunkPut(key, f, f.cost())
		} else {
			ix.Cover.Missing++
			continue
		}
		switch f.skip {
		case "":
		case SkipCut:
			ix.Cover.Cut++
		default:
			ix.Cover.Skipped++
		}
		ix.files = append(ix.files, indexedFile{file, f})
	}
	return ix, nil
}

// trunkTreeAt lista los archivos de código de @tx, carpeta a carpeta y por orden de nombre.
func (s *Service) trunkTreeAt(ctx context.Context, p store.Project, base string, tx uint64) (*trunkTree, error) {
	key := "t|" + base + "|" + strconv.FormatUint(tx, 10)
	if got, ok := trunkGet(key); ok {
		return got.(*trunkTree), nil
	}
	out := &trunkTree{}
	dirs, bytes := 0, int64(0)
	stack := []string{""}
	for len(stack) > 0 {
		if dirs >= TrunkMaxDirs {
			out.cut = true
			break
		}
		dir := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		dirs++
		t, err := s.JD.TreePage(ctx, p.JigdProject, tx, dir, 10_000, "")
		if err != nil {
			return nil, err
		}
		out.cut = out.cut || t.Next != nil
		var sub []string
		for _, e := range t.Entries {
			path := e.Name
			if dir != "" {
				path = dir + "/" + e.Name
			}
			switch {
			case e.Kind == "dir":
				if !depDir(e.Name) { // no se abren, y así tampoco cuentan en Cover
					sub = append(sub, path)
				}
			case e.Kind != "file" || LangOf(path) == "":
			case len(out.files) >= TrunkMaxFiles || bytes >= TrunkMaxBytes:
				out.over++
			default:
				if e.Size <= MaxBytes {
					bytes += e.Size
				}
				version := e.LastTx
				if version == 0 { // sin él no hay forma de saber si cambió: vale para este @N
					version = tx
				}
				out.files = append(out.files, trunkPath{path: path, tx: version, size: e.Size})
			}
		}
		slices.Reverse(sub)
		stack = append(stack, sub...)
	}
	sort.Slice(out.files, func(i, j int) bool { return out.files[i].path < out.files[j].path })
	trunkPut(key, out, out.cost())
	return out, nil
}

// trunkRead lee y analiza una versión de archivo, con los mismos topes que el índice de principal.
func (s *Service) trunkRead(ctx context.Context, p store.Project, file trunkPath) (*trunkFile, error) {
	lang := LangOf(file.path)
	if file.size > MaxBytes {
		return &trunkFile{lang: lang, skip: "grande"}, nil
	}
	data, _, err := s.JD.ReadFile(ctx, p.JigdProject, file.tx, file.path, MaxBytes)
	if err != nil {
		if ctx.Err() == nil && fileFault(err) {
			return &trunkFile{lang: lang, skip: "ilegible"}, nil
		}
		return nil, err
	}
	return parseTrunkFile(file.path, data)
}

func parseTrunkFile(path string, data []byte) (*trunkFile, error) {
	lang := LangOf(path)
	f := &trunkFile{lang: lang, skip: Skip(path, data)}
	if f.skip != "" || lang == "" {
		return f, nil
	}
	var err error
	if f.syms, f.words, err = analyze(lang, data); err != nil {
		return nil, err
	}
	if len(f.syms) > maxSymbolsPerFile {
		f.syms, f.skip = f.syms[:maxSymbolsPerFile], SkipCut
	}
	if len(f.words) > maxWordsPerFile {
		f.words, f.skip = f.words[:maxWordsPerFile], SkipCut
	}
	// Las cadenas cortadas del texto retendrían el archivo entero.
	for i := range f.syms {
		f.syms[i].Name, f.syms[i].Scope = strings.Clone(f.syms[i].Name), strings.Clone(f.syms[i].Scope)
		f.syms[i].Sig = strings.Clone(f.syms[i].Sig)
	}
	for i := range f.words {
		f.words[i] = strings.Clone(f.words[i])
	}
	slices.Sort(f.words)
	return f, nil
}

func (x indexedFile) def(sy Symbol) Def {
	return Def{Name: sy.Name, Kind: sy.Kind, Lang: x.f.lang, Path: x.path, Tx: x.tx, Line: sy.Line, Col: sy.Col, Scope: sy.Scope, Sig: claves.Redact(sy.Sig)}
}

// Search es Service.Search sobre el índice del tronco: primero el nombre exacto, luego los que empiezan por el texto y, con
// Contains, los que lo llevan dentro; en cada grupo, los más cortos antes.
func (ix *TrunkIndex) Search(q Query) []Def {
	text := strings.ToLower(strings.TrimSpace(q.Text))
	if text == "" {
		return nil
	}
	if q.Limit <= 0 {
		q.Limit = 50
	}
	var hits [3][]Def // por grupo y cada uno con su tope: muchos de los que solo lo contienen no dejan fuera al exacto
	for _, x := range ix.files {
		for _, sy := range x.f.syms {
			lower, rank := strings.ToLower(sy.Name), 0
			switch {
			case lower == text:
			case strings.HasPrefix(lower, text):
				rank = 1
			case q.Contains && strings.Contains(lower, text):
				rank = 2
			default:
				continue
			}
			if len(q.Kinds) > 0 && !slices.Contains(q.Kinds, sy.Kind) || len(q.Langs) > 0 && !slices.Contains(q.Langs, x.f.lang) {
				continue
			}
			if len(hits[rank]) < 20*searchCandidates {
				hits[rank] = append(hits[rank], x.def(sy))
			}
		}
	}
	out := []Def{}
	for _, group := range hits {
		slices.SortStableFunc(group, func(a, b Def) int {
			if len(a.Name) != len(b.Name) {
				return len(a.Name) - len(b.Name)
			}
			return strings.Compare(a.Name, b.Name)
		})
		out = append(out, group[:min(len(group), q.Limit-len(out))]...)
	}
	return out
}

// Defs devuelve dónde se define un nombre, por ruta.
func (ix *TrunkIndex) Defs(name string, limit int) []Def {
	var out []Def
	for _, x := range ix.files {
		for _, sy := range x.f.syms {
			if sy.Name == name && len(out) < limit {
				out = append(out, x.def(sy))
			}
		}
	}
	return out
}

// Known dice cuáles de esos nombres se definen en el tronco.
func (ix *TrunkIndex) Known(names []string) map[string]bool {
	want := make(map[string]bool, len(names))
	for _, n := range names {
		want[n] = true
	}
	known := map[string]bool{}
	for _, x := range ix.files {
		for _, sy := range x.f.syms {
			if want[sy.Name] {
				known[sy.Name] = true
			}
		}
	}
	return known
}

// Totals cuenta las definiciones y los archivos que tienen alguna.
func (ix *TrunkIndex) Totals() Totals {
	var t Totals
	for _, x := range ix.files {
		if len(x.f.syms) > 0 {
			t.Files++
			t.Symbols += len(x.f.syms)
		}
	}
	return t
}

// TrunkReferences es References en un tronco: los archivos salen del índice en memoria y sus líneas, de jig.
func (s *Service) TrunkReferences(ctx context.Context, p store.Project, ix *TrunkIndex, name, from string, lim RefLimits) (Refs, error) {
	ctx = jigd.WithTrunk(ctx, ix.Trunk)
	var files []RefFile
	for _, x := range ix.files {
		if _, found := slices.BinarySearch(x.f.words, name); found && len(files) <= lim.Files {
			files = append(files, RefFile{Path: x.path, Tx: x.tx, Lang: x.f.lang})
		}
	}
	more := len(files) > lim.Files
	if more {
		files = files[:lim.Files]
	}
	out := s.refsIn(ctx, p, files, ix.Defs(name, 300), name, from, lim, nil)
	out.MoreFiles = out.MoreFiles || more
	return out, nil
}

// TrunkChanges pide a jig la ficha de los @N de un tronco (el índice de cambios de la base es el de principal). De los que no
// lleguen no se dice nada.
func (s *Service) TrunkChanges(ctx context.Context, p store.Project, trunk string, txs []uint64) map[uint64]Change {
	ctx, cancel := context.WithTimeout(jigd.WithTrunk(ctx, trunk), changesBudget)
	defer cancel()
	out := map[uint64]Change{}
	for _, tx := range txs {
		if _, seen := out[tx]; seen || tx == 0 || len(out) >= trunkWhy {
			continue
		}
		sh, err := s.JD.Show(ctx, p.JigdProject, tx)
		if err != nil {
			continue
		}
		c := Change{Tx: tx, Agent: sh.Agent, Motive: claves.Redact(sh.Motive), At: time.UnixMilli(sh.TimeUnixMs), WholeFile: true}
		if sh.Human != nil {
			c.Human = *sh.Human
		}
		out[tx] = c
	}
	return out
}

// FileAt lee el esquema de la versión que un archivo tiene en @tx de un tronco, sin indexar nada más. size es lo que pesa.
func (s *Service) FileAt(ctx context.Context, p store.Project, trunk, path string, tx uint64, size int64) (FileSymbols, error) {
	f, err := s.trunkRead(jigd.WithTrunk(ctx, trunk), p, trunkPath{path: path, tx: tx, size: size})
	if err != nil {
		return FileSymbols{}, err
	}
	out := FileSymbols{Lang: f.lang, Skip: f.skip, Indexed: true, Symbols: f.syms}
	for i := range out.Symbols {
		out.Symbols[i].Sig = claves.Redact(out.Symbols[i].Sig)
	}
	return out, nil
}
