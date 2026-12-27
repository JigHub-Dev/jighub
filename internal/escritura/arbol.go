package escritura

import (
	"context"
	"errors"
	"path"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/textos"
	"jighub/internal/udiff"
)

// Lister lee una carpeta del tronco (jigd.Client).
type Lister interface {
	Tree(ctx context.Context, project string, tx uint64, path string) (jigd.Tree, error)
}

// Tree lee las carpetas de @tx que hacen falta, una vez cada una.
type Tree struct {
	jd      Lister
	project string
	tx      uint64
	dirs    map[string]map[string]jigd.TreeEntry
	folds   map[string]map[string]string // por carpeta: nombre plegado -> nombre
}

// NewTree mira el árbol de @tx de project (tx 0: un tronco vacío).
func NewTree(jd Lister, project string, tx uint64) *Tree {
	return &Tree{jd: jd, project: project, tx: tx, dirs: map[string]map[string]jigd.TreeEntry{}}
}

func (t *Tree) list(ctx context.Context, dir string) (map[string]jigd.TreeEntry, error) {
	if m, ok := t.dirs[dir]; ok {
		return m, nil
	}
	m := map[string]jigd.TreeEntry{}
	if t.tx > 0 {
		tr, err := t.jd.Tree(ctx, t.project, t.tx, dir)
		if err != nil && !(dir == "" && jigd.IsNotFound(err)) {
			return nil, err
		}
		for _, e := range tr.Entries {
			m[e.Name] = e
		}
	}
	t.dirs[dir] = m
	return m, nil
}

// Entry es lo que hay en la ruta exacta p; false si no está (o un tramo de la ruta no es una carpeta).
func (t *Tree) Entry(ctx context.Context, p string) (jigd.TreeEntry, bool, error) {
	dir, name := path.Split(p)
	entries, err := t.list(ctx, strings.TrimSuffix(dir, "/"))
	if err != nil {
		var je *jigd.Error
		if jigd.IsNotFound(err) || errors.As(err, &je) && je.Code == "InvalidArgument" {
			return jigd.TreeEntry{}, false, nil
		}
		return jigd.TreeEntry{}, false, err
	}
	e, ok := entries[name]
	return e, ok, nil
}

// folded indexa una carpeta por nombre plegado, una sola vez.
func (t *Tree) folded(dir string, entries map[string]jigd.TreeEntry) map[string]string {
	if m, ok := t.folds[dir]; ok {
		return m
	}
	m := make(map[string]string, len(entries))
	for name := range entries {
		m[udiff.FoldPath(name)] = name
	}
	if t.folds == nil {
		t.folds = map[string]map[string]string{}
	}
	t.folds[dir] = m
	return m
}

// Target es lo que hay en el tronco donde iría una ruta.
type Target struct {
	Replaces bool
	LastTx   uint64 // el último cambio que tocó el archivo que se reemplaza
	Why      string // por qué no se puede escribir ahí
	// SameButCase es el archivo que ya está en esa ruta escrito con otras mayúsculas o acentos (va con Why).
	SameButCase string
	say         func(context.Context) string
}

// WhyIn es Why en el idioma de ctx.
func (t Target) WhyIn(ctx context.Context) string {
	if t.say == nil {
		return t.Why
	}
	return t.say(ctx)
}

// blocked es un Target que no se puede escribir, con el porqué en los dos idiomas.
func blocked(say func(context.Context) string) Target {
	return Target{Why: say(idioma.Con(context.Background(), "es")), say: say}
}

// Target dice qué hay en @tx donde iría p.
func (t *Tree) Target(ctx context.Context, p string) (Target, error) {
	segs := strings.Split(p, "/")
	dir := ""
	for i, seg := range segs {
		entries, err := t.list(ctx, dir)
		if err != nil {
			return Target{}, err
		}
		here := path.Join(dir, seg)
		e, ok := entries[seg]
		last := i == len(segs)-1
		if !ok {
			if name, clash := t.folded(dir, entries)[udiff.FoldPath(seg)]; clash {
				twin := path.Join(dir, name)
				out := blocked(func(c context.Context) string { return textos.RevisionAgentesArbolSoloMayusculas.T(c, twin) })
				if last && entries[name].Kind == "file" {
					out.SameButCase = path.Join(dir, name)
				}
				return out, nil
			}
			return Target{}, nil // desde aquí todo es nuevo
		}
		switch {
		case e.Kind == "symlink":
			return blocked(func(c context.Context) string { return textos.RevisionAgentesArbolEnlace.T(c, here) }), nil
		case last && e.Kind == "dir":
			return blocked(func(c context.Context) string { return textos.RevisionAgentesArbolHayCarpeta.T(c, here) }), nil
		case last:
			return Target{Replaces: true, LastTx: e.LastTx}, nil
		case e.Kind != "dir":
			return blocked(func(c context.Context) string { return textos.RevisionAgentesArbolEsArchivo.T(c, here) }), nil
		}
		dir = here
	}
	return Target{}, nil
}
