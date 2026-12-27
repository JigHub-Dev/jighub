package vcodigo

import (
	"jighub/internal/histlineas"
	"jighub/internal/web/vistas/vbase"
	"strconv"
)

// LineHistoryVM es el dato de la historia de un tramo de líneas.
type LineHistoryVM struct {
	vbase.Page
	L        vbase.CodeLinks
	Path     string
	Form     string // lo escrito en el campo de líneas
	From, To int
	Now      []QuoteRow // el tramo tal como está en L.Tx
	NowMore  int
	Steps    []LineStepRow
	De       map[uint64]vbase.DeLaPropuesta // por @N
	Ran      bool                           // hubo recorrido
	Note     string                         // por qué se dejó de mirar
	Next     string                         // dirección para seguir con lo anterior
	Ask      string                         // por qué no hay recorrido
}

// LineStepRow es un cambio que tocó el tramo.
type LineStepRow struct {
	histlineas.Step
	Motive string
	State  vbase.TxState
	// FormatOnly: el proyecto lo lista como cambio de solo formato (blame.IgnoreFile).
	FormatOnly bool
}

// blockSpan es el tramo `12` o `12-30` de un bloque de la autoría, sin pasar del más largo que se sigue.
func BlockSpanV(from, count int) string {
	count = min(count, histlineas.MaxLines)
	if count <= 1 {
		return strconv.Itoa(from)
	}
	return strconv.Itoa(from) + "-" + strconv.Itoa(from+count-1)
}

// Span es «línea 3» o «líneas 3 a 9».
func (r LineStepRow) Span() string { return LineQuoteVM{From: r.From, To: r.To}.Span() }

// Anchor es el `#L3-L9` del tramo en la vista del archivo.
func (r LineStepRow) Anchor() string { return lineAnchor(r.From, r.To) }

func lineAnchor(from, to int) string {
	if from == to {
		return "#L" + strconv.Itoa(from)
	}
	return "#L" + strconv.Itoa(from) + "-L" + strconv.Itoa(to)
}

func lineRowClass(kind byte) string {
	switch kind {
	case '+':
		return "hlin-mas"
	case '-':
		return "hlin-menos"
	}
	return "hlin-igual"
}

func lineNumber(n int) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}
