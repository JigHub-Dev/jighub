package symbols

import (
	"context"
	"slices"
	"strconv"
	"sync"

	"jighub/internal/obs"
	"jighub/internal/store"
)

// Dónde se usa un nombre: los archivos de @tx que lo contienen (índice de palabras) y sus líneas, leídas de jig solo para
// esos archivos. Lo comparten la web, la API y el MCP.

// refReaders son los archivos que se leen y analizan a la vez: cada uno ocupa varios MB y la consulta aparta 32.
const refReaders = 2

// RefLimits acota una respuesta de usos.
type RefLimits struct {
	Files   int // archivos
	PerFile int // líneas por archivo
	Total   int // líneas en total
}

// RefLine es un uso.
type RefLine struct {
	Occurrence
	IsDef bool
}

// RefHit son los usos de un archivo.
type RefHit struct {
	Path  string
	Tx    uint64 // versión del archivo: su último cambio hasta el @N que se mira
	Count int    // usos del archivo, contando los que no van en Lines
	More  int
	Lines []RefLine
}

// Refs son los usos de un nombre.
type Refs struct {
	Files     []RefHit
	Total     int
	MoreFiles bool // hay más archivos que no se miraron o no se pudieron leer
	Capped    bool // se llegó al tope de líneas
	Failed    bool // algún archivo no se pudo leer: la lista no está completa
}

// References busca los usos de name en @tx, primero en `from`. `keep` permite a quien llama recordar lo hallado en cada
// versión (es inmutable); con nil se lee siempre.
func (s *Service) References(ctx context.Context, p store.Project, tx uint64, name, from string, lim RefLimits,
	keep RefMemo) (Refs, error) {
	var out Refs
	files, err := s.RefFiles(ctx, p, tx, name, lim.Files+1)
	if err != nil {
		return out, err
	}
	if len(files) > lim.Files {
		out.MoreFiles, files = true, files[:lim.Files]
	}
	defs, err := s.Defs(ctx, p, tx, name, 300)
	if err != nil {
		return out, err
	}
	var missing []RefFile
	for _, f := range files {
		if keep == nil || !keep.Has(f) {
			missing = append(missing, f)
		}
	}
	read := map[RefFile]Uses{}
	s.usosPorTandas(ctx, p, tx, missing, name, keep != nil, func(f RefFile, u Uses) {
		read[f] = u
		if keep != nil {
			_, _ = keep.Keep(f, func(context.Context) (Uses, error) { return u, nil })
		}
	})
	res := s.refsIn(ctx, p, files, defs, name, from, lim, func(f RefFile) (Uses, error) {
		one := func(rctx context.Context) (Uses, error) {
			if u, ok := read[f]; ok {
				return u, nil
			}
			return s.Occurrences(rctx, p, f, name)
		}
		if keep == nil {
			return one(ctx)
		}
		return keep.Keep(f, one)
	})
	res.MoreFiles = res.MoreFiles || out.MoreFiles
	return res, nil
}

// refsIn lee las líneas de name en files (primero from); defs marca cuáles son definiciones. Lo comparten el índice de principal
// y el de otro tronco.
func (s *Service) refsIn(ctx context.Context, p store.Project, files []RefFile, defs []Def, name, from string, lim RefLimits,
	occurrences func(RefFile) (Uses, error)) Refs {
	var out Refs
	if from != "" {
		slices.SortStableFunc(files, func(a, b RefFile) int {
			switch {
			case a.Path == from && b.Path != from:
				return -1
			case b.Path == from && a.Path != from:
				return 1
			}
			return 0
		})
	}
	isDef := map[string]bool{}
	for _, d := range defs {
		isDef[d.Path+":"+strconv.Itoa(d.Line)] = true
	}
	if occurrences == nil {
		occurrences = func(f RefFile) (Uses, error) { return s.Occurrences(ctx, p, f, name) }
	}
	type found struct {
		uses Uses
		err  error
	}
	res := make([]found, len(files))
	var wg sync.WaitGroup
	sem := make(chan struct{}, refReaders)
	for i, f := range files {
		if ctx.Err() != nil {
			res[i].err = ctx.Err()
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			defer obs.Rescue("symbols.usos", &res[i].err)
			uses, err := occurrences(f)
			res[i] = found{uses, err}
		}()
	}
	wg.Wait()
	for i, f := range files {
		if res[i].err != nil { // no se da la lista por completa
			out.Failed, out.MoreFiles = true, true
			continue
		}
		if res[i].uses.Count == 0 {
			continue
		}
		hit := RefHit{Path: f.Path, Tx: f.Tx, Count: res[i].uses.Count}
		for _, o := range res[i].uses.Lines {
			if out.Total >= lim.Total {
				out.Capped = true
				break
			}
			if len(hit.Lines) >= lim.PerFile {
				break
			}
			hit.Lines = append(hit.Lines, RefLine{Occurrence: o, IsDef: isDef[f.Path+":"+strconv.Itoa(o.Line)]})
			out.Total++
		}
		hit.More = hit.Count - len(hit.Lines)
		if len(hit.Lines) > 0 {
			out.Files = append(out.Files, hit)
		}
	}
	return out
}
