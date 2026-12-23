package comparar

// Las dos versiones de un archivo para analizarlas (el resumen de revisión, docs/diseno/RESUMEN-DE-REVISION.md), con lo que
// parece una clave tapado igual que en su diff: ninguna definición ni firma lo enseña.

import (
	"context"
	"unicode/utf8"

	"jighub/internal/claves"
	"jighub/internal/udiff"
)

// Texts es lo que se puede analizar de un archivo que no está igual en los dos lados.
type Texts struct {
	// Old es la versión de Base y New la de Head, ya tapadas; nil si no existe de ese lado o no se analiza.
	Old, New []byte
	Binary   bool
	Why      string // por qué no se analiza un archivo de texto
	// Added y Removed son líneas; solo valen con Counted.
	Added, Removed int
	Counted        bool
}

// ReadTexts lee lo que en Base está en old y en Head en path. read son los bytes que leyó, para el tope de quien pide varias.
func ReadTexts(ctx context.Context, jc Jig, p Pair, old, path string, limit int64) (out Texts, readBytes int, err error) {
	a, b, err := both(ctx, jc, p, old, path, limit)
	if err != nil {
		return out, 0, err
	}
	readBytes = len(a.data) + len(b.data)
	switch {
	case a.big || b.big:
		out.Why = "pesa demasiado"
		return out, readBytes, nil
	case a.link || b.link:
		out.Why = "es un enlace simbólico"
		return out, readBytes, nil
	case claves.Binary(a.data) || claves.Binary(b.data) || !utf8.Valid(a.data) || !utf8.Valid(b.data):
		out.Binary, out.Counted = true, true // no tiene líneas que contar
		return out, readBytes, nil
	}
	_, textA, okA := masked(a.data)
	_, textB, okB := masked(b.data)
	if !okA || !okB {
		out.Why = "lleva demasiadas cosas que parecen claves"
		return out, readBytes, nil
	}
	if a.exists {
		out.Old = []byte(textA)
	}
	if b.exists {
		out.New = []byte(textB)
	}
	d := udiff.Make(ctx, textA, textB)
	out.Added, out.Removed, out.Counted = d.Added, d.Removed, d.Compared()
	return out, readBytes, nil
}
