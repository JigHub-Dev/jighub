package vcodigo

import (
	"context"
	"strconv"
	"strings"
	"time"

	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// SecretAction es un botón de una fila.
type SecretAction struct{ State, Label string }

// SecretRow es un hallazgo en la página.
type SecretRow struct {
	ID, Label, Hint, Where, FileHref, TxLabel, TxHref, Author, Note, MarkedBy string
	PillKind, PillIcon, PillText                                              string
	Found, MarkedAt                                                           time.Time
	Held                                                                      bool // retenida: no entró
	Actions                                                                   []SecretAction
	Blocked                                                                   string // por qué quien mira no tiene botones
}

// block quita los botones de una clave abierta que quien mira escribió y no puede cerrar.
func (row *SecretRow) Block(ctx context.Context) {
	if row.Held {
		row.Note = textos.CuentasTokensRetuvoRepite.T(ctx)
	}
	row.Actions = nil
	row.Blocked = textos.CuentasTokensNoLaMarcas.T(ctx)
}

// SecretsVM es el dato de la página.
type SecretsVM struct {
	vbase.Page
	Rows                              []SecretRow
	Open, Hidden                      int64
	CanManage, Detect, Hold, Full     bool
	Scanned                           bool
	ScannedTip, HistoryLeft           int64
	SkippedBinary, SkippedLarge, Deps int32
	Unchecked                         []string
	UncheckedCount                    int32
}

// Unread dice qué se saltó porque el proyecto no lo entregó o no cabía revisarlo entero; vacío si nada.
func (vm SecretsVM) Unread(ctx context.Context) string {
	if vm.UncheckedCount == 0 {
		return ""
	}
	list := strings.Join(vm.Unchecked, "; ")
	if more := int(vm.UncheckedCount) - len(vm.Unchecked); more > 0 {
		list += textos.CuentasTokensYMas.T(ctx, more)
	}
	return textos.CuentasTokensNoRevisado.T(ctx, list)
}

// Progress dice hasta dónde se revisó.
func (vm SecretsVM) Progress(ctx context.Context) string {
	switch {
	case !vm.Detect && len(vm.Rows) == 0:
		return ""
	case !vm.Detect:
		return textos.CuentasTokensAnotadoAntes.T(ctx)
	case !vm.Scanned:
		return textos.CuentasTokensSinRevisar.T(ctx)
	}
	// Con sitios saltados no se dice «revisado»: se recorrió, y el aviso de abajo nombra lo que falta.
	whole, partial := textos.CuentasTokensRevisadoHasta, textos.CuentasTokensRevisadoEntro
	if vm.UncheckedCount > 0 {
		whole, partial = textos.CuentasTokensRecorridoHasta, textos.CuentasTokensRecorridoEntro
	}
	tip := strconv.FormatInt(vm.ScannedTip, 10)
	if vm.HistoryLeft > 0 {
		return partial.T(ctx, tip, strconv.FormatInt(vm.HistoryLeft, 10))
	}
	return whole.T(ctx, tip)
}

// Skipped dice qué no se miró; vacío si se miró todo.
func (vm SecretsVM) Skipped(ctx context.Context) string {
	var parts []string
	if n := int(vm.SkippedBinary); n > 0 {
		parts = append(parts, textos.CuentasTokensBinarios.T(ctx, n))
	}
	if n := int(vm.SkippedLarge); n > 0 {
		parts = append(parts, textos.CuentasTokensGrandes.T(ctx, n))
	}
	if n := int(vm.Deps); n > 0 {
		parts = append(parts, textos.CuentasTokensDeDependencias.T(ctx, n))
	}
	if len(parts) == 0 {
		return ""
	}
	return textos.CuentasTokensNoMirados.T(ctx, strings.Join(parts, ", "))
}
