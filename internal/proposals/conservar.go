// Al subir otra versión desde un derivado, lo que se cambió en la propuesta (sugerencias aplicadas, ediciones) y el derivado no
// tiene no se pierde: se junta a tres vías con lo que el derivado trae ahora, o no se sube nada y se dicen las rutas que chocan.

package proposals

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/store"
	"jighub/internal/udiff"
)

// kept es lo que hay que conservar al subir otra versión desde el derivado.
type kept struct {
	prev          SourceInput // el rango de la última versión que salió del derivado
	base, curBase uint64      // la base de aquella versión y la de la actual
	current       []Change    // la versión actual, con su contenido
	paths         []string    // lo que se conservó (lo llena keepEdits)
}

// editsToKeep dice si la propuesta tiene algo escrito en ella además de lo que vino de src; nil: no hay nada que mirar.
func (s *Service) editsToKeep(ctx context.Context, cur Proposal, src SourceInput) (*kept, error) {
	if cur.Source == nil || cur.Source.ProjectID != src.Project.ID {
		return nil, nil
	}
	revs, err := s.Revisions(ctx, cur)
	if err != nil {
		return nil, err
	}
	var written bool
	var last Revision
	for _, r := range revs {
		switch r.Source {
		case uuid.Nil:
			written = true
		case src.Project.ID:
			if r.Rev > last.Rev {
				last = r
			}
		}
	}
	if !written || last.Rev == 0 {
		return nil, nil
	}
	current, err := s.changesFull(ctx, cur)
	if err != nil {
		return nil, err
	}
	return &kept{
		prev: SourceInput{Project: src.Project, Trunk: cur.Source.Trunk, From: cur.Source.From, To: cur.Source.To},
		base: last.BaseTx, curBase: cur.BaseTx, current: current,
	}, nil
}

// keepEdits pone sobre ts (lo que el derivado trae ahora, sobre base) lo que la versión actual cambió respecto a lo que el
// derivado traía antes.
func (s *Service) keepEdits(ctx context.Context, p store.Project, base uint64, k *kept, ts []target) ([]target, error) {
	// Lo de antes, sobre la base de la versión actual: así lo que solo trajo el tronco al ponerla al día no cuenta como cambio
	// hecho en ella. Si ahí ya no se puede calcular (chocó y se resolvió en la propuesta), sobre la base en que se calculó.
	oldBase := k.curBase
	old, err := s.fromSource(ctx, p, oldBase, k.prev)
	if err != nil && IsUserError(err) && k.base != oldBase {
		oldBase = k.base
		old, err = s.fromSource(ctx, p, oldBase, k.prev)
	}
	if err != nil {
		return nil, err
	}
	state := func(t target) file {
		if t.op == "delete" {
			return file{}
		}
		return file{content: t.next, exec: t.exec, exists: true}
	}
	was, now, next := map[string]file{}, map[string]file{}, map[string]file{}
	for _, t := range old {
		was[t.path] = state(t)
	}
	for _, t := range ts {
		next[t.path] = state(t)
	}
	for _, c := range k.current {
		if c.Op == "rename" && c.OldPath != "" {
			now[c.OldPath] = file{}
		}
		if c.Op == "delete" {
			now[c.Path] = file{}
		} else {
			now[c.Path] = file{content: c.content, exec: c.Executable, exists: true}
		}
	}
	all := maps.Clone(was)
	maps.Copy(all, now)
	var clashes []string
	held := 0
	at := func(m map[string]file, tx uint64, path string) (file, error) {
		if f, ok := m[path]; ok {
			return f, nil
		}
		f, err := s.fileAt(ctx, held, p.JigdProject, tx, path)
		held += len(f.content)
		return f, err
	}
	for _, path := range slices.Sorted(maps.Keys(all)) {
		o, err := at(was, oldBase, path)
		if err != nil {
			return nil, err
		}
		c, err := at(now, k.curBase, path)
		if err != nil {
			return nil, err
		}
		if c.same(o) {
			continue // en la propuesta no se tocó
		}
		trunk, err := at(nil, base, path)
		if err != nil {
			return nil, err
		}
		n, inNext := next[path]
		if !inNext {
			n = trunk
		}
		if n.same(c) {
			continue // el derivado ya lo trae
		}
		r := c
		if !n.same(o) {
			if !o.exists || !n.exists || !c.exists || isBinary(o.content) || isBinary(n.content) || isBinary(c.content) {
				clashes = append(clashes, path)
				continue
			}
			merged, ok := udiff.Merge3(ctx, string(o.content), string(n.content), string(c.content))
			if !ok {
				clashes = append(clashes, path)
				continue
			}
			r = file{content: []byte(merged), exec: n.exec, exists: true}
			if c.exec != o.exec {
				r.exec = c.exec
			}
		} else if _, touched := now[path]; !touched {
			r = trunk // la propuesta dejó de tocarlo: queda como esté el tronco
		}
		if r.same(n) {
			continue
		}
		k.paths = append(k.paths, path)
		i := slices.IndexFunc(ts, func(t target) bool { return t.path == path })
		if r.same(trunk) {
			if i >= 0 {
				ts = slices.Delete(ts, i, i+1)
			}
			continue
		}
		t := target{path: path, base: trunk.content, baseExists: trunk.exists, exec: r.exec}
		switch {
		case !r.exists:
			t.op, t.exec = "delete", trunk.exec
		case !trunk.exists:
			t.op, t.next = "add", append([]byte{}, r.content...)
		default:
			t.op, t.next = "modify", append([]byte{}, r.content...)
			t.modeSet = r.exec != trunk.exec
		}
		if i >= 0 {
			ts[i] = t
		} else {
			ts = append(ts, t)
		}
	}
	if len(clashes) > 0 {
		return nil, fail("La propuesta lleva cambios hechos en ella (sugerencias o ediciones) que tu derivado no tiene y que chocan con lo que subes en: %s. No se subió nada: llévalos a tu derivado y vuelve a subir.", strings.Join(clashes, ", "))
	}
	return ts, nil
}

// noteKept añade a la nota de la versión lo que se conservó, si cabe: se ve en la lista de versiones.
func noteKept(note string, paths []string) string {
	if len(paths) == 0 {
		return note
	}
	out := strings.TrimSpace(note + " (conserva lo cambiado en la propuesta: " + strings.Join(paths, ", ") + ")")
	if len(out) > MaxNote {
		return note
	}
	return out
}
