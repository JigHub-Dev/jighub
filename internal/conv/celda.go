package conv

// Comentarios sobre una celda de un cuaderno o una fila de una tabla (docs/diseno/CAMBIOS-POR-CELDAS.md). Son comentarios por
// línea, anclados a la línea donde empieza la celda; el número de la celda viaja en su contexto, sin cambiar el esquema.

import (
	"errors"
	"strconv"

	"jighub/internal/celdas"
)

// ErrBadCell es pedir un comentario sobre una celda o una fila que no se puede anclar.
var ErrBadCell = errors.New("esa celda o fila no está en esa versión de un archivo de este cambio (se dan path, side y cell, sin line ni start)")

// CellAnchor ancla un comentario a la celda o la fila n de data, que es la versión del lado side de path.
func CellAnchor(tx uint64, path, side string, data []byte, n int) (*Anchor, error) {
	if side != "old" && side != "new" {
		return nil, ErrBadCell
	}
	line, text, ok := celdas.Locate(path, data, n)
	if !ok {
		return nil, ErrBadCell
	}
	c := CtxLine{Op: " ", Text: text, Cell: n}
	if side == "old" {
		c.Old = line
	} else {
		c.New = line
	}
	return &Anchor{Tx: tx, Path: path, Side: side, Line: line, Ctx: []CtxLine{c}}, nil
}

// Cell es el número de la celda o la fila comentada; 0 si el comentario es de líneas.
func (a *CommentAnchor) Cell() int {
	for _, l := range a.Ctx {
		if l.Cell > 0 {
			return l.Cell
		}
	}
	return 0
}

// CellName es «celda 3» o «fila 4»; "" si el comentario es de líneas.
func (a *CommentAnchor) CellName() string {
	n := a.Cell()
	if n == 0 {
		return ""
	}
	noun := celdas.Noun(a.Path)
	if noun == "" {
		noun = "celda"
	}
	return noun + " " + strconv.Itoa(n)
}
