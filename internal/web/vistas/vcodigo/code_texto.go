package vcodigo

import (
	"context"
	"strconv"
	"strings"

	"jighub/internal/histtexto"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// TextHistoryVM es el dato de la búsqueda de un texto en la historia.
type TextHistoryVM struct {
	vbase.Page
	L        vbase.CodeLinks
	Q, Path  string
	Regex    bool // Q es una expresión regular
	Agent    string
	Since    string // AAAA-MM-DD, como se escribió
	Until    string
	Hits     []TextHitRow
	Ran      bool // hubo recorrido
	Looked   int
	Note     string // por qué se dejó de mirar
	Next     string // dirección para seguir con lo anterior
	Unread   []uint64
	MoreSkip int
	Ask      string // por qué no hay recorrido
}

// TextHitRow es un cambio que añadió, quitó o movió el texto.
type TextHitRow struct {
	histtexto.Hit
	Motive string
	State  vbase.TxState
}

func textHitPill(k histtexto.Kind) (string, idioma.Texto) {
	switch k {
	case histtexto.Added:
		return "ok", textos.CodigoVerLoPuso
	case histtexto.Removed:
		return "alerta", textos.CodigoVerLoQuito
	}
	return "info", textos.CodigoVerLoMovio
}

// lineValue y blockValue son lo que se escribe en cada cuadro: uno de una línea no puede llevar saltos.
func (vm TextHistoryVM) lineValue() string {
	if histtexto.MultiLine(vm.Q) {
		return ""
	}
	return vm.Q
}

func (vm TextHistoryVM) blockValue() string {
	if histtexto.MultiLine(vm.Q) {
		return vm.Q
	}
	return ""
}

// action es adonde va el formulario: la misma dirección sin consulta (un formulario GET la reemplaza).
func (vm TextHistoryVM) Action() string { return vm.L.TextHistory("", "") }

func textHitLineNumber(kind byte, old, new int) string {
	if kind == '-' {
		return lineNumber(old)
	}
	return lineNumber(new)
}

// unreadText nombra los cambios con algo sin leer.
func unreadText(ctx context.Context, tx []uint64, more int) string {
	names := make([]string, len(tx))
	for i, t := range tx {
		names[i] = "@" + strconv.FormatUint(t, 10)
	}
	out := strings.Join(names, ", ")
	if more > 0 {
		out += " " + textos.CodigoVerY.T(ctx, textos.CodigoVerCambiosMas.T(ctx, more))
	}
	return out
}
