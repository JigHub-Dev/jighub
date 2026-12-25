package proposals

// Propuestas entre un derivado y su original, en los dos sentidos: proponer al original lo del derivado, y traer al derivado lo
// nuevo del original. Son dos proyectos de jig y `graft` no cruza proyectos, así que jighub lee los dos árboles y arma el cambio
// archivo por archivo. Quién puede leer la fuente lo decide quien llama, con los permisos de la organización de la fuente.

import (
	"bytes"
	"context"
	"errors"
	"math"
	"slices"

	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tope"
	"jighub/internal/trunks"
	"jighub/internal/udiff"
)

// linked dice si src es un derivado de p o el original de p.
func linked(p, src store.Project) bool {
	if p.ID == src.ID {
		return false
	}
	return src.OriginProjectID != nil && *src.OriginProjectID == p.ID || p.OriginProjectID != nil && *p.OriginProjectID == src.ID
}

// file es lo que un árbol tiene en una ruta.
type file struct {
	content []byte
	exec    bool
	exists  bool
}

func (f file) same(o file) bool {
	return f.exists == o.exists && f.exec == o.exec && bytes.Equal(f.content, o.content)
}

func (s *Service) fileAt(ctx context.Context, loaded int, project string, tx uint64, path string) (f file, err error) {
	f.content, f.exec, f.exists, err = s.readHolding(ctx, loaded, project, tx, path)
	var big *jigd.ContentTooLarge
	if errors.As(err, &big) {
		err = bigFile{big}
	}
	return f, err
}

// bigFile es un archivo que pesa más de lo que admite una propuesta. Es a la vez un fallo que se enseña tal cual (IsUserError) y,
// para quien quiere decirlo a su manera (aldia.go), el *jigd.ContentTooLarge que dice cuál.
type bigFile struct{ big *jigd.ContentTooLarge }

func (b bigFile) Error() string { return fileTooBig(b.big.Path, b.big.Size) }

func (b bigFile) Unwrap() []error { return []error{b.big, &Error{Msg: b.Error()}} }

// fromSource arma el cambio que va de From a To en el proyecto fuente sobre el proyecto p en `base`, mezclando a tres vías: lo que
// p ya tiene se salta, lo que p no tocó se toma entero y lo que tocaron los dos se mezcla por líneas o se rechaza con su ruta.
func (s *Service) fromSource(ctx context.Context, p store.Project, base uint64, src SourceInput) ([]target, error) {
	if !linked(p, src.Project) {
		return nil, fail("Ese proyecto no es un derivado de este ni su original.")
	}
	// Una fila en duda no trae ni recibe: su nombre puede ser hoy el proyecto de otro.
	if p.JigdDoubtMs != nil || src.Project.JigdDoubtMs != nil {
		return nil, fail("No se puede traer nada entre estos proyectos hasta decidir si el que tiene jig es el mismo o es otro.")
	}
	if src.Trunk != "" {
		if trunks.ValidTrunkName(src.Trunk) != nil {
			return nil, fail("Ese tronco no es válido.")
		}
		// @1 es el nacimiento del tronco, con el árbol entero de donde salió: desde @0 se propondría todo ese árbol.
		if src.From == 0 {
			return nil, fail("En un tronco el rango empieza en @1, su nacimiento, o después.")
		}
	}
	if src.To <= src.From {
		return nil, fail("El rango de origen va de un @N a otro más nuevo (por ejemplo @%d..@%d).", src.From, src.From+1)
	}
	from := src.Project.JigdProject
	// Solo las lecturas del origen van a su tronco: lo que hay en p se lee siempre de `principal`.
	theirCtx := jigd.WithTrunk(ctx, src.Trunk)
	// Al proponer de vuelta, lo que el derivado trajo del original dentro del rango (had..got) no es cambio suyo (aldia.go).
	// Solo nombres: el texto del rango puede pesar decenas de megas y aquí no se usa.
	var d jigd.Diff
	var had, got uint64
	var left []string // lo que se dejó fuera al traer (aldia.go): no se descuenta como traído, o proponer lo revertiría
	err := tope.Heavy.Await(ctx, waitWeight(0), func() (err error) {
		if had, got, err = s.broughtInRange(ctx, p, src); err != nil {
			return err
		}
		if got > had {
			if left, err = s.excluded(rls.WithOrg(ctx, src.Project.OrgID), src.Project.ID, p.ID, src.From, src.To); err != nil {
				return err
			}
		}
		d, err = s.jig.DiffRange(theirCtx, from, src.From, src.To, "", true)
		var refused *jigd.Error
		if errors.As(err, &refused) && (refused.Code == "NotFound" || refused.Code == "InvalidArgument") {
			return fail("No se encontró ese rango en el origen: comprueba el tronco y que @%d y @%d existan en él.", src.From, src.To)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if d.Next != nil {
		return nil, fail("Ese rango toca demasiados archivos: hazlo por partes, con un @N más cercano.")
	}
	// `fork` es el derivado, sea la fuente (se propone de vuelta) o el destino (se trae de su original).
	back := derivedFrom(src.Project, p)
	fork, forkCtx := p, ctx
	var done map[string][]joined
	switch {
	case back:
		fork, forkCtx = src.Project, theirCtx
		if done, err = s.joinedPaths(ctx, p, fork, src.Trunk, src.From, src.To, base); err != nil {
			return nil, err
		}
	case src.Trunk == "":
		if done, err = s.joinedPaths(ctx, src.Project, p, "", 0, math.MaxInt64, src.To); err != nil {
			return nil, err
		}
		for path, chain := range done { // lo de hasta @From ya está en el punto de partida
			done[path] = slices.DeleteFunc(chain, func(j joined) bool { return j.merged <= src.From })
		}
	}
	var paths []string
	for _, f := range d.Files {
		paths = append(paths, f.Path)
		if f.Op == "rename" && f.OldPath != "" {
			paths = append(paths, f.OldPath)
		}
	}
	slices.Sort(paths)
	paths = slices.Compact(paths)
	if got > had { // lo que está igual que en el original al que se puso al día no cuenta ni para el tope de archivos
		if paths, err = s.differing(ctx, &listing{s: s, project: from, tx: src.To}, &listing{s: s, project: p.JigdProject, tx: got}, paths); err != nil {
			return nil, err
		}
	}
	if back {
		more, err := s.changedAfterJoin(theirCtx, from, src.To, done, paths)
		if err != nil {
			return nil, err
		}
		paths = append(paths, more...)
		slices.Sort(paths)
	}
	// El tope de la propuesta cuenta lo que de verdad cambia (al final del bucle); este solo acota cuánto se lee para saberlo.
	most := CurrentLimits().Files
	if len(paths) > 10*most {
		return nil, fail("Ese rango toca %d archivos: propónlo por partes, con un @N más cercano.", len(paths))
	}
	var out []target
	count := 0 // archivos que cambian o chocan
	var clashes []string
	var read budget
	for _, path := range paths {
		if err := udiff.ValidPath(path); err != nil {
			return nil, fail("%v", err)
		}
		was, err := s.fileAt(theirCtx, read.held, from, src.From, path)
		if err != nil {
			return nil, err
		}
		theirs, err := s.fileAt(theirCtx, read.held+len(was.content), from, src.To, path)
		if err != nil {
			return nil, err
		}
		if got > had && !slices.Contains(left, path) {
			merged, ok, err := s.withBrought(ctx, read.held+len(was.content)+len(theirs.content), p, had, got, path, was)
			if err != nil {
				return nil, err
			}
			if !ok {
				count++
				clashes = append(clashes, path)
				continue
			}
			was = merged
		}
		mine, err := s.fileAt(ctx, read.held+len(was.content)+len(theirs.content), p.JigdProject, base, path)
		if err != nil {
			return nil, err
		}
		// Lo ya unido de esta ruta que cuenta es el punto común (unido.go); lo que lo traído después ya incluye va en `was`
		// (withBrought, arriba).
		original := mine
		if !back {
			original = theirs
		}
		chain := done[path]
		if !slices.Contains(left, path) {
			chain = slices.DeleteFunc(slices.Clone(chain), func(j joined) bool { return j.merged <= got })
		}
		if len(chain) > 0 && !original.same(was) { // si el original volvió a como estaba, lo unido ya no está en él
			loaded := read.held + len(was.content) + len(theirs.content) + len(mine.content)
			point, ok, err := commonPoint(ctx, was, original, chain, !back, func(j joined) (file, bool, error) {
				point, err := s.fileAt(forkCtx, loaded, fork.JigdProject, j.tx, path)
				if err != nil || got == 0 || slices.Contains(left, path) {
					return point, true, err
				}
				at, err := s.syncedAt(rls.WithOrg(ctx, fork.OrgID), fork, p, j.tx)
				if err != nil || got <= at {
					return point, true, err
				}
				return s.withBrought(ctx, loaded+len(point.content), p, at, got, path, point)
			})
			if err != nil {
				return nil, err
			}
			if !ok {
				count++
				clashes = append(clashes, path)
				continue
			}
			was = point
		}
		if theirs.same(mine) || theirs.same(was) {
			continue
		}
		next := theirs
		if !mine.same(was) {
			if !was.exists || !theirs.exists || !mine.exists || isBinary(was.content) || isBinary(theirs.content) || isBinary(mine.content) {
				count++
				clashes = append(clashes, path)
				continue
			}
			merged, ok := udiff.Merge3(ctx, string(was.content), string(mine.content), string(theirs.content))
			if !ok {
				count++
				clashes = append(clashes, path)
				continue
			}
			next.content = []byte(merged)
			if theirs.exec == was.exec {
				next.exec = mine.exec
			}
			if next.same(mine) {
				continue
			}
		}
		if count++; count > most {
			continue // ya no cabe: solo se cuenta, para decir cuánto sobra
		}
		t := target{path: path, base: mine.content, baseExists: mine.exists, exec: next.exec}
		switch {
		case !next.exists:
			t.op, t.exec = "delete", mine.exec
		case !mine.exists:
			t.op, t.next = "add", append([]byte{}, next.content...)
		default:
			t.op, t.next = "modify", append([]byte{}, next.content...)
		}
		if err := read.add(t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	if count > most {
		return nil, fail("Ese rango toca %d archivos y una propuesta admite hasta %d (sobran %d): hazlo por partes, con un @N más cercano.", count, most, count-most)
	}
	if len(clashes) > 0 {
		return out, clashError(clashes) // lo que sí se puede mezclar va con el error: «Traer» aparta antes lo que no trae
	}
	return out, nil
}
