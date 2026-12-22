package proposals

// Propuestas entre un derivado y su original, en los dos sentidos: proponer al original lo del derivado, y traer al derivado lo
// nuevo del original. Son dos proyectos de jig y `graft` no cruza proyectos, así que jighub lee los dos árboles y arma el cambio
// archivo por archivo. Quién puede leer la fuente lo decide quien llama, con los permisos de la organización de la fuente.

import (
	"bytes"
	"context"
	"slices"

	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tope"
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
	return f, err
}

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
	if src.To <= src.From {
		return nil, fail("El rango de origen va de un @N a otro más nuevo (por ejemplo @%d..@%d).", src.From, src.From+1)
	}
	from := src.Project.JigdProject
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
		d, err = s.jig.DiffRange(ctx, from, src.From, src.To, "", true)
		return err
	})
	if err != nil {
		return nil, err
	}
	if d.Next != nil {
		return nil, fail("Ese rango toca demasiados archivos: hazlo por partes, con un @N más cercano.")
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
		if paths, err = s.ownPaths(ctx, p, src, got, paths); err != nil {
			return nil, err
		}
	}
	if len(paths) > MaxFiles {
		return nil, fail("Ese rango toca %d archivos y una propuesta admite hasta %d: hazlo por partes, con un @N más cercano.", len(paths), MaxFiles)
	}
	var out []target
	var clashes []string
	var read budget
	for _, path := range paths {
		if err := udiff.ValidPath(path); err != nil {
			return nil, fail("%v", err)
		}
		was, err := s.fileAt(ctx, read.held, from, src.From, path)
		if err != nil {
			return nil, err
		}
		theirs, err := s.fileAt(ctx, read.held+len(was.content), from, src.To, path)
		if err != nil {
			return nil, err
		}
		if got > had && !slices.Contains(left, path) {
			merged, ok, err := s.withBrought(ctx, read.held+len(was.content)+len(theirs.content), p, had, got, path, was)
			if err != nil {
				return nil, err
			}
			if !ok {
				clashes = append(clashes, path)
				continue
			}
			was = merged
		}
		mine, err := s.fileAt(ctx, read.held+len(was.content)+len(theirs.content), p.JigdProject, base, path)
		if err != nil {
			return nil, err
		}
		if theirs.same(mine) || theirs.same(was) {
			continue
		}
		next := theirs
		if !mine.same(was) {
			if !was.exists || !theirs.exists || !mine.exists || isBinary(was.content) || isBinary(theirs.content) || isBinary(mine.content) {
				clashes = append(clashes, path)
				continue
			}
			merged, ok := udiff.Merge3(ctx, string(was.content), string(mine.content), string(theirs.content))
			if !ok {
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
	if len(clashes) > 0 {
		return out, clashError(clashes) // lo que sí se puede mezclar va con el error: «Traer» aparta antes lo que no trae
	}
	return out, nil
}
