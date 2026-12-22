package md

import (
	"context"
	"sort"

	"jighub/internal/pintor"
)

// Located es una referencia de un texto y el byte donde empieza (con su prefijo de proyecto, si lo lleva).
type Located struct {
	At    int
	Token Token
}

// Locate devuelve todas las referencias y menciones de un markdown que se pintarían como tales, por orden de aparición: es para
// quien reescribe unas y escapa otras (la importación de issues). No mira el código ni los enlaces, ni lo ya escapado con barra.
// Lo que pasa de los topes no se lee: tampoco se pinta con enlaces.
func Locate(ctx context.Context, src string) ([]Located, error) {
	if !mayRefer([]byte(src)) || tooCostly([]byte(src)) {
		return nil, nil
	}
	return ask(ctx, "md.locate", []byte(src), env(), func() ([]Located, error) { return locateHere(src) })
}

// locateHere es Locate en este proceso (ver aparte.go).
func locateHere(src string) ([]Located, error) {
	var at []Located
	if read, err := study([]byte(src), func() { parseRich([]byte(src), keyWhere, &at) }); !read {
		return nil, err
	}
	sort.Slice(at, func(i, j int) bool { return at[i].At < at[j].At })
	return at, nil
}

func init() {
	pintor.Register("md.locate", func(src []byte, e Env) ([]Located, error) { e.apply(); return locateHere(string(src)) })
}
