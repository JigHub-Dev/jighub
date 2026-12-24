package codesearch

import (
	"bytes"
	"cmp"
	"context"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/obs"
)

// Reader es lo que se necesita de jigd para indexar: recorrer el árbol y leer contenidos por tandas.
type Reader interface {
	TreeReader
	Blobs(ctx context.Context, project string, tx uint64, hashes []string) (map[string][]byte, error)
}

// Progress es cómo va el índice de un @N.
type Progress struct {
	Files   int  // archivos del árbol
	Unique  int  // contenidos distintos (un hash puede estar en varias rutas)
	Missing int  // contenidos que faltan por indexar
	Left    int  // contenidos que no caben en los topes: no se indexan
	Full    bool // el tope de la instalación está alcanzado y este proyecto no tenía nada en el índice
	Omitted Omitted
	Failed  int // lecturas que fallaron (se reintentan la próxima vez)
}

// Done dice si no queda nada por indexar. Con Left > 0 hay archivos en los que no se puede buscar (Result.Unindexed).
func (p Progress) Done() bool { return p.Missing == 0 && p.Failed == 0 }

// Omitted cuenta los archivos del árbol que no se indexan, por motivo.
type Omitted struct{ Binary, Minified, Large, NoHash int }

// Total es la suma de los omitidos.
func (o Omitted) Total() int { return o.Binary + o.Minified + o.Large + o.NoHash }

// Classify decide si un contenido se indexa; devuelve el motivo de omisión o "".
func Classify(data []byte) string {
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return SkipBinary
	}
	longest, cur := 0, 0
	for _, b := range data {
		if b == '\n' {
			longest = max(longest, cur)
			cur = 0
		} else {
			cur++
		}
	}
	if max(longest, cur) > maxLineLen {
		return SkipMinified
	}
	return ""
}

// Indexer pone al día el índice de un árbol.
type Indexer struct {
	DB       DB
	Jigd     Reader
	Parallel int   // lecturas a jigd a la vez (4 por defecto)
	Tip      bool  // el árbol es la punta: si no cabe, desplaza a lo que no está en ella
	MaxBytes int64 // texto que se guarda del proyecto (0: MaxProjectBytes)
	MaxTotal int64 // texto de todos los proyectos a partir del cual no entran nuevos (0: MaxTotalBytes)
}

// Ensure indexa los contenidos que faltan de la instantánea y devuelve cómo quedó. Se detiene cuando ctx vence: lo hecho se queda
// y la siguiente llamada sigue donde quedó (cada archivo se guarda por separado y de forma idempotente).
func (ix *Indexer) Ensure(ctx context.Context, projectID uuid.UUID, jigdProject string, snap *Snapshot) (pr Progress, err error) {
	pr = Progress{Files: len(snap.Files)}
	defer func() {
		if err != nil && pr.Missing == 0 {
			pr.Missing = max(pr.Unique, 1) // un error nunca deja el árbol como listo
		}
	}()
	hashes := snap.Hashes()
	pr.Unique = len(hashes)
	known, stale, err := indexedTree(ctx, ix.DB, projectID, hashes, ix.Tip)
	if err != nil {
		return pr, err
	}
	// un representante por hash: la ruta y el tamaño con los que se pide el contenido
	rep := make(map[string]File, len(hashes))
	for _, f := range snap.Files {
		if f.Hash == "" {
			continue
		}
		if _, ok := rep[f.Hash]; !ok {
			rep[f.Hash] = f
		}
	}
	var todo []File
	for _, h := range hashes {
		if _, ok := known[h]; ok {
			continue
		}
		f := rep[h]
		if f.Size > MaxIndexBytes && !authz.DiskFull() { // no hace falta leerlo para saber que se omite
			if err := save(ctx, ix.DB, projectID, h, nil, f.Size, SkipLarge, ix.Tip); err != nil {
				return pr, err
			}
			known[h] = SkipLarge
			continue
		}
		todo = append(todo, f)
	}
	if err := touch(ctx, ix.DB, projectID, stale, ix.Tip); err != nil {
		return pr, err
	}
	// Con el disco casi lleno no se escribe índice (tampoco al buscar desde una página): se busca en lo que ya está.
	if len(todo) > 0 && authz.DiskFull() {
		pr.Missing = len(todo)
		return pr, authz.ErrDiskFull
	}
	var room int64
	if len(todo) > 0 {
		liberar, err := turno(ctx)
		if err != nil {
			pr.Missing = len(todo) // sin puesto dentro del plazo: queda para la cola o el siguiente sondeo
			return pr, err
		}
		defer liberar()
		if room, pr.Full, err = ix.room(ctx, projectID, hashes, todo); err != nil {
			return pr, err
		}
		defer func() {
			if err := ix.count(ctx, projectID); err != nil {
				slog.Warn("índice de texto: no se apuntó cuánto guarda el proyecto", "error", err)
			}
		}()
		// De menor a mayor: con el tope lleno quedan fuera los más grandes y se puede buscar en el mayor número de archivos.
		slices.SortStableFunc(todo, func(a, b File) int { return cmp.Compare(a.Size, b.Size) })
	}
	par := ix.Parallel
	if par <= 0 {
		par = 4
	}
	var (
		mu     sync.Mutex
		wg     sync.WaitGroup
		failed atomic.Int64
		sem    = make(chan struct{}, par)
	)
	// Por rondas: se admite lo que cabe contando cada archivo por entero y, al saber cuáles no guardan texto (binarios,
	// minificados), su sitio vuelve a estar libre para los siguientes.
	for len(todo) > 0 && ctx.Err() == nil {
		n, free := 0, room
		for n < len(todo) && todo[n].Size <= free {
			free -= todo[n].Size
			n++
		}
		if n == 0 {
			pr.Left = len(todo)
			break
		}
		round := todo[:n]
		todo = todo[n:]
		// Por tandas.
		for rest := round; len(rest) > 0 && ctx.Err() == nil; {
			k := jigd.Tanda(len(rest), func(i int) int64 { return rest[i].Size })
			batch := rest[:k]
			rest = rest[k:]
			sem <- struct{}{}
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() { <-sem }()
				var broke error
				defer func() {
					if broke != nil {
						failed.Add(int64(len(batch)))
					}
				}()
				defer obs.Rescue("codesearch.indice", &broke)
				hashes := make([]string, len(batch))
				for i, f := range batch {
					hashes[i] = f.Hash
				}
				data, err := ix.Jigd.Blobs(ctx, jigdProject, snap.Tx, hashes)
				if err != nil {
					if ctx.Err() == nil {
						failed.Add(int64(len(batch)))
					}
					return
				}
				for _, f := range batch {
					if ctx.Err() != nil {
						return
					}
					skip, err := ix.one(ctx, projectID, f, data[f.Hash])
					if err != nil {
						if ctx.Err() == nil {
							failed.Add(1)
						}
						continue
					}
					mu.Lock()
					known[f.Hash] = skip
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
		for _, f := range round {
			if skip, ok := known[f.Hash]; ok && skip == "" {
				room -= f.Size
			}
		}
	}
	pr.Failed = int(failed.Load())
	for _, h := range hashes {
		if _, ok := known[h]; !ok {
			pr.Missing++
		}
	}
	pr.Missing -= pr.Left
	// omitidos: por archivo (no por contenido), que es lo que el usuario ve en el árbol
	for _, f := range snap.Files {
		if f.Hash == "" { // jigd no dio su huella: no se puede indexar
			pr.Omitted.NoHash++
			continue
		}
		switch known[f.Hash] {
		case SkipBinary:
			pr.Omitted.Binary++
		case SkipMinified:
			pr.Omitted.Minified++
		case SkipLarge:
			pr.Omitted.Large++
		}
	}
	if pr.Done() {
		return pr, nil
	}
	return pr, ctx.Err()
}

// room es el texto que aún cabe en el proyecto para indexar todo. En la punta, si no alcanza, antes se borra lo que no está en ella.
// full dice que no cabe nada porque el proyecto no tenía texto en el índice y la instalación ya alcanzó su tope.
func (ix *Indexer) room(ctx context.Context, project uuid.UUID, hashes []string, todo []File) (room int64, full bool, err error) {
	used, err := textBytes(ctx, ix.DB, project)
	if err != nil {
		return 0, false, err
	}
	if limit := ix.totalLimit(); used == 0 && limit > 0 {
		total, err := totalBytes(ctx, ix.DB)
		if err != nil || total >= limit {
			return 0, err == nil, err
		}
	}
	need := int64(0)
	for _, f := range todo {
		need += f.Size
	}
	if ix.Tip && used+need > ix.limit() {
		if _, _, err := ix.prune(ctx, project, hashes, time.Now().Add(time.Minute)); err != nil {
			return 0, false, err
		}
		if used, err = textBytes(ctx, ix.DB, project); err != nil {
			return 0, false, err
		}
	}
	return ix.limit() - used, false, nil
}

// one clasifica y guarda un contenido. Devuelve el motivo de omisión ("" si se indexó).
func (ix *Indexer) one(ctx context.Context, projectID uuid.UUID, f File, data []byte) (string, error) {
	size := int64(len(data))
	if size > MaxIndexBytes {
		return SkipLarge, save(ctx, ix.DB, projectID, f.Hash, nil, size, SkipLarge, ix.Tip)
	}
	if skip := Classify(data); skip != "" {
		return skip, save(ctx, ix.DB, projectID, f.Hash, nil, size, skip, ix.Tip)
	}
	s := string(data)
	return "", save(ctx, ix.DB, projectID, f.Hash, &s, size, "", ix.Tip)
}
