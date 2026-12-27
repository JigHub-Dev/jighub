package codesearch

import (
	"context"
	"slices"
	"sort"
	"strings"
	"sync"

	"jighub/internal/jigd"
	"jighub/internal/obs"
	"jighub/internal/tope"
)

// File es un archivo del árbol de un @N.
type File struct {
	Path   string
	Hash   string // huella del contenido que da `tree`; vacía si jigd no la entrega
	Size   int64
	LastTx uint64 // el último @N que tocó el archivo
}

// Snapshot es la lista de archivos de un @N (los enlaces simbólicos no entran), ordenada por ruta.
type Snapshot struct {
	Tx    uint64
	Files []File
	// Lo que Select daría sin filtros de ruta, apartado una vez al leer la lista: no cambia mientras sea este @N.
	clean []File
	noise int
	// En un árbol grande, las rutas de Files en minúsculas, seguidas y separadas por saltos, y dónde empieza cada una.
	lower  string
	starts []int32
}

// narrowFrom: desde cuántos archivos compensa guardar lower; por debajo, recorrer la lista cuesta menos de un milisegundo.
const narrowFrom = 10_000

// Narrow acorta files, lo que dio Select, a las rutas que llevan word sin distinguir mayúsculas, para no preparar una por una
// las demás. Si files es otra lista, o el árbol no es grande, la devuelve tal cual.
func (s *Snapshot) Narrow(files []File, word string) []File {
	if len(files) != len(s.clean) || len(files) == 0 || &files[0] != &s.clean[0] {
		return files
	}
	out, ok := s.containing(word, s.noise > 0)
	if !ok {
		return files
	}
	return out
}

// containing son los archivos de Files cuya ruta lleva lit, en orden, sin el ruido si se pide; false si no se puede saber así.
func (s *Snapshot) containing(lit string, quiet bool) (out []File, ok bool) {
	lit = strings.ToLower(lit)
	if s.lower == "" || lit == "" || strings.ContainsAny(lit, "*?\n") {
		return nil, false
	}
	for at := 0; ; {
		hit := strings.Index(s.lower[at:], lit)
		if hit < 0 {
			return out, true
		}
		i, found := slices.BinarySearch(s.starts, int32(at+hit))
		if !found {
			i--
		}
		if !quiet || !IsNoise(s.Files[i].Path) {
			out = append(out, s.Files[i])
		}
		if i+1 == len(s.starts) {
			return out, true
		}
		at = int(s.starts[i+1])
	}
}

// fold arma lower.
func (s *Snapshot) fold() {
	if len(s.Files) < narrowFrom {
		return
	}
	size := 0
	for _, f := range s.Files {
		size += len(f.Path) + 1
	}
	var b strings.Builder
	b.Grow(size)
	s.starts = make([]int32, len(s.Files))
	for i, f := range s.Files {
		s.starts[i] = int32(b.Len())
		b.WriteString(strings.ToLower(f.Path))
		b.WriteByte('\n')
	}
	s.lower = b.String()
}

// Select es Select sobre la lista entera. Sin filtros de ruta ni de lenguaje ya está apartado y no se vuelve a mirar archivo por
// archivo.
func (s *Snapshot) Select(ctx context.Context, f Filters) (files []File, noise int, err error) {
	if f.byPath() || s.clean == nil {
		all := s.Files
		// Un ruta: o archivo: sin comodines lo cumplen solo rutas que lo llevan, y con él puesto el ruido no se aparta.
		if must := slices.Concat(f.Paths, f.Names); len(must) > 0 {
			longest := slices.MaxFunc(must, func(a, b string) int { return len(a) - len(b) })
			if out, ok := s.containing(longest, false); ok {
				all = out
			}
		}
		return Select(ctx, f, all)
	}
	return s.clean, s.noise, ctx.Err()
}

// tidy aparta el ruido. Sin nada fuera, clean es la misma lista.
func (s *Snapshot) tidy() *Snapshot {
	s.fold()
	for _, f := range s.Files {
		if IsNoise(f.Path) {
			s.noise++
		}
	}
	if s.noise == 0 {
		s.clean = s.Files[:len(s.Files):len(s.Files)]
		return s
	}
	s.clean = make([]File, 0, len(s.Files)-s.noise)
	for _, f := range s.Files {
		if !IsNoise(f.Path) {
			s.clean = append(s.clean, f)
		}
	}
	return s
}

// Hashes devuelve los hashes distintos del árbol.
func (s *Snapshot) Hashes() []string {
	seen := make(map[string]bool, len(s.Files))
	var out []string
	for _, f := range s.Files {
		if f.Hash != "" && !seen[f.Hash] {
			seen[f.Hash] = true
			out = append(out, f.Hash)
		}
	}
	return out
}

// TreeReader es lo que se necesita de jigd para recorrer un árbol.
type TreeReader interface {
	Tree(ctx context.Context, project string, tx uint64, path string) (jigd.Tree, error)
}

const (
	walkParallel = 8
	// walkFiles es cuántos archivos pueden colgar, sumados, de las carpetas que se piden a la vez.
	walkFiles = 16_000
)

// under son los archivos de la instantánea que cuelgan de la carpeta dir (las rutas están ordenadas).
func (s *Snapshot) under(dir string) []File {
	prefix := dir + "/"
	lo := sort.Search(len(s.Files), func(i int) bool { return s.Files[i].Path >= prefix })
	hi := lo
	for hi < len(s.Files) && strings.HasPrefix(s.Files[hi].Path, prefix) {
		hi++
	}
	return s.Files[lo:hi]
}

// treeLister es quien sabe además pedir la lista entera en páginas (`tree_files`, de `jighubd`).
type treeLister interface {
	TreeFiles(ctx context.Context, project string, tx uint64, after string) (jigd.FileList, bool, error)
}

// walk recorre el árbol de @tx. Sin prev y contra `jighubd`, la lista llega entera en unas pocas páginas. `tree` de jig lista una
// carpeta por llamada, así que sin eso se piden las carpetas en paralelo, un máximo de 8 a la vez. Con prev (la instantánea de un
// @N anterior del mismo tronco) no se baja a las carpetas cuyo último cambio es de antes: son iguales y se copian de prev. Así,
// tras un land, un proyecto de miles de carpetas se relee con las pocas llamadas de las carpetas tocadas.
//
// La memoria está acotada también mientras se lee: se rechaza con ErrListTooBig en cuanto la lista no va a caber (la raíz ya dice
// cuántos archivos hay) y las carpetas con muchos archivos no se piden juntas, porque cada respuesta está entera en memoria. Lo
// que la lista pasa de freeList se toma de memory y queda anotado en borrowed; sin sitio, ErrListBusy.
func walk(ctx context.Context, jd TreeReader, project string, tx uint64, prev *Snapshot, memory *tope.Memory, borrowed *loan) (*Snapshot, error) {
	if prev != nil && prev.Tx > tx {
		prev = nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	one := listLimit(memory)

	type folder struct {
		path  string
		files int // los que cuelgan de ella, según jig
	}
	var (
		mu       sync.Mutex
		turn     = sync.NewCond(&mu)
		wg       sync.WaitGroup
		firstErr error
		files    []File
		pending  = []folder{{}}
		busy     int   // llamadas en curso
		asked    int   // archivos bajo las carpetas que se están pidiendo
		size     int64 // lo que retiene lo leído hasta ahora, carpetas por pedir incluidas
	)
	// fail y charge se llaman con mu tomado.
	fail := func(err error) {
		if firstErr == nil {
			firstErr = err
			cancel()
		}
	}
	charge := func(n int64) {
		size += n
		switch {
		case size > one:
			fail(ErrListTooBig)
		case !borrowed.cover(memory, size):
			fail(ErrListBusy)
		}
	}
	read := func(dir folder, tr jigd.Tree) {
		if dir.path == "" {
			total := 0
			for _, e := range tr.Entries {
				if e.Kind == "dir" {
					total += e.Files
				} else {
					total++
				}
			}
			if int64(total) > one/minFileCost {
				fail(ErrListTooBig)
				return
			}
		}
		for _, e := range tr.Entries {
			if firstErr != nil {
				return
			}
			switch e.Kind {
			case "dir":
				if prev != nil && e.LastTx > 0 && e.LastTx <= prev.Tx {
					for _, f := range prev.under(e.Path) {
						files = append(files, f)
						if charge(fileCost(f)); firstErr != nil {
							return
						}
					}
					continue
				}
				pending = append(pending, folder{e.Path, e.Files})
				charge(textCost(e.Path))
			case "file":
				h := ""
				if e.Hash != nil {
					h = *e.Hash
				}
				f := File{Path: e.Path, Hash: h, Size: e.Size, LastTx: e.LastTx}
				files = append(files, f)
				charge(fileCost(f))
			}
		}
	}
	// Con prev salen a cuenta las pocas carpetas tocadas; sin él, la lista por páginas, que se cortan en cuanto no cabe.
	if l, ok := jd.(treeLister); ok && prev == nil {
		for at, after := tx, ""; firstErr == nil; {
			var (
				page  jigd.FileList
				known bool
			)
			if err := jigd.Paced(ctx, func() (err error) {
				page, known, err = l.TreeFiles(ctx, project, at, after)
				return err
			}); err != nil {
				return nil, err
			}
			if !known {
				break
			}
			pending = nil
			for _, e := range page.Files {
				f := File{Path: e.Path, Hash: e.Hash, Size: e.Size, LastTx: e.LastTx}
				files = append(files, f)
				if charge(fileCost(f)); firstErr != nil {
					break
				}
			}
			if page.Next == "" {
				break
			}
			at, after = page.Tx, page.Next
		}
	}
	work := func() {
		mu.Lock()
		defer mu.Unlock()
		defer turn.Broadcast()
		for {
			// Con nada en curso se pide lo que sea, aunque solo pase del máximo.
			for firstErr == nil && busy > 0 && (len(pending) == 0 || asked+pending[len(pending)-1].files > walkFiles) {
				turn.Wait()
			}
			if err := ctx.Err(); err != nil {
				fail(err)
			}
			if firstErr != nil || len(pending) == 0 {
				return
			}
			dir := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			busy++
			asked += dir.files
			mu.Unlock()
			var (
				tr    jigd.Tree
				err   error
				broke error
			)
			func() {
				defer obs.Rescue("codesearch.foto", &broke)
				// Un recorrido del árbol entero es un trabajo masivo: a su turno, y si jig está ocupado espera.
				err = jigd.Paced(ctx, func() (err error) {
					tr, err = jd.Tree(ctx, project, tx, dir.path)
					return err
				})
			}()
			mu.Lock()
			busy--
			asked -= dir.files
			switch {
			case broke != nil:
				fail(broke)
			case err != nil:
				fail(err)
			case firstErr == nil:
				func() {
					defer obs.Rescue("codesearch.foto", &broke)
					read(dir, tr)
				}()
				if broke != nil {
					fail(broke)
				}
			}
			turn.Broadcast()
		}
	}
	for range walkParallel {
		wg.Add(1)
		go func() {
			defer wg.Done()
			work()
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	if cap(files)-len(files) > len(files)/8 {
		files = append(make([]File, 0, len(files)), files...)
	}
	sort.Slice(files, func(i, j int) bool { return strings.Compare(files[i].Path, files[j].Path) < 0 })
	return (&Snapshot{Tx: tx, Files: files}).tidy(), nil
}
