package web

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"sort"
	"strings"

	"jighub/internal/jigd"
	"jighub/internal/web/vistas/vcodigo"
)

// cleanPath normaliza una ruta de usuario dentro del proyecto y rechaza las que se salen o son absolutas.
func cleanPath(p string) (string, error) {
	p = strings.Trim(p, "/")
	if p == "" {
		return "", nil
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "." || seg == "" || strings.ContainsRune(seg, 0) || saleDeSuCarpeta(seg) {
			return "", errors.New("ruta inválida") // idioma: no
		}
	}
	return path.Clean(p), nil
}

// saleDeSuCarpeta dice si el tramo es «..» o lo contiene tomando la barra invertida por separador, como Windows al
// descomprimir. Por lo demás «\» es una letra más de un nombre: git y jig la admiten, y ese archivo se lee y se descarga.
func saleDeSuCarpeta(seg string) bool { return slices.Contains(strings.Split(seg, `\`), "..") }

// Listing es lo que se leyó de una carpeta: toda, o un tramo de una grande.
type Listing struct {
	Entries []vcodigo.Entry // carpetas primero y por nombre
	Total   int             // cuántas entradas tiene la carpeta
	Next    string          // en un tramo, el nombre desde el que sigue jig ("" al acabar)
}

// Whole dice si Entries es la carpeta entera.
func (l Listing) Whole() bool { return l.Total <= len(l.Entries) }

// listTree lista una carpeta de @tx entera con `tree` de jigd (un solo viaje, con el último @N de cada entrada): carpetas primero
// y por nombre. Una ruta que no existe en ese @N, o que es un archivo, es os.ErrNotExist.
func listTree(ctx context.Context, jd *jigd.Client, project string, tx uint64, rel string) ([]vcodigo.Entry, error) {
	l, err := listTramo(ctx, jd, project, tx, rel, 0, "")
	return l.Entries, err
}

// listTramo es listTree con los tramos de jigd.TreePage: el corte lo hace jig por bytes del nombre y aquí solo se ordena lo que
// llegó. Con un jig anterior a los tramos la respuesta es la carpeta entera.
func listTramo(ctx context.Context, jd *jigd.Client, project string, tx uint64, rel string, limit int, after string) (Listing, error) {
	tr, err := jd.TreePage(ctx, project, tx, rel, limit, after)
	if err != nil {
		return Listing{}, errDeArbol(err, rel, tx)
	}
	out := entradasDe(tr.Entries)
	l := Listing{Entries: out, Total: len(out)}
	if tr.Total != nil {
		l.Total = *tr.Total
	}
	if tr.Next != nil {
		l.Next = *tr.Next
	}
	return l, nil
}

// errDeArbol traduce el fallo de `tree`: una ruta que no existe en ese @N, o que es un archivo, es os.ErrNotExist.
func errDeArbol(err error, rel string, tx uint64) error {
	var je *jigd.Error
	if jigd.IsNotFound(err) {
		return fmt.Errorf("%s no existe en @%d: %w", rel, tx, os.ErrNotExist) // idioma: no
	}
	if errors.As(err, &je) && je.Code == "InvalidArgument" { // la ruta es un archivo
		return fmt.Errorf("%s no es una carpeta de @%d: %w", rel, tx, os.ErrNotExist) // idioma: no
	}
	return err
}

// entradasDe son las entradas de `tree` como las enseña el explorador: carpetas primero y por nombre.
func entradasDe(es []jigd.TreeEntry) []vcodigo.Entry {
	out := make([]vcodigo.Entry, 0, len(es))
	for _, e := range es {
		out = append(out, vcodigo.Entry{Name: e.Name, Path: e.Path, Dir: e.Kind == "dir", Symlink: e.Kind == "symlink", Size: e.Size, LastTx: e.LastTx, Files: e.Files})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}
