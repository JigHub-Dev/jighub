package web

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"sort"
	"strings"

	"jighub/internal/jigd"
)

// Entry es un elemento de una carpeta del árbol.
type Entry struct {
	Name    string
	Path    string
	Dir     bool
	Symlink bool
	Size    int64
	LastTx  uint64 // el último @N que tocó la entrada (o algo dentro de ella)
	Files   int    // en una carpeta, cuántos archivos hay debajo
}

// cleanPath normaliza una ruta de usuario dentro del proyecto y rechaza las que se salen o son absolutas.
func cleanPath(p string) (string, error) {
	p = strings.Trim(p, "/")
	if p == "" {
		return "", nil
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." || seg == "." || seg == "" || strings.ContainsRune(seg, 0) || strings.Contains(seg, "\\") {
			return "", errors.New("ruta inválida")
		}
	}
	return path.Clean(p), nil
}

// Listing es lo que se leyó de una carpeta: toda, o un tramo de una grande.
type Listing struct {
	Entries []Entry // carpetas primero y por nombre
	Total   int     // cuántas entradas tiene la carpeta
	Next    string  // en un tramo, el nombre desde el que sigue jig ("" al acabar)
}

// Whole dice si Entries es la carpeta entera.
func (l Listing) Whole() bool { return l.Total <= len(l.Entries) }

// listTree lista una carpeta de @tx entera con `tree` de jigd (un solo viaje, con el último @N de cada entrada): carpetas primero
// y por nombre. Una ruta que no existe en ese @N, o que es un archivo, es os.ErrNotExist.
func listTree(ctx context.Context, jd *jigd.Client, project string, tx uint64, rel string) ([]Entry, error) {
	l, err := listTramo(ctx, jd, project, tx, rel, 0, "")
	return l.Entries, err
}

// listTramo es listTree con los tramos de jigd.TreePage: el corte lo hace jig por bytes del nombre y aquí solo se ordena lo que
// llegó. Con un jig anterior a los tramos la respuesta es la carpeta entera.
func listTramo(ctx context.Context, jd *jigd.Client, project string, tx uint64, rel string, limit int, after string) (Listing, error) {
	tr, err := jd.TreePage(ctx, project, tx, rel, limit, after)
	if err != nil {
		var je *jigd.Error
		if jigd.IsNotFound(err) {
			return Listing{}, fmt.Errorf("%s no existe en @%d: %w", rel, tx, os.ErrNotExist)
		}
		if errors.As(err, &je) && je.Code == "InvalidArgument" { // la ruta es un archivo
			return Listing{}, fmt.Errorf("%s no es una carpeta de @%d: %w", rel, tx, os.ErrNotExist)
		}
		return Listing{}, err
	}
	out := make([]Entry, 0, len(tr.Entries))
	for _, e := range tr.Entries {
		out = append(out, Entry{Name: e.Name, Path: e.Path, Dir: e.Kind == "dir", Symlink: e.Kind == "symlink", Size: e.Size, LastTx: e.LastTx, Files: e.Files})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	l := Listing{Entries: out, Total: len(out)}
	if tr.Total != nil {
		l.Total = *tr.Total
	}
	if tr.Next != nil {
		l.Next = *tr.Next
	}
	return l, nil
}
