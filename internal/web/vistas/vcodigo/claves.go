package vcodigo

import (
	"jighub/internal/web/vistas/vbase"
	"strconv"
	"strings"
	"time"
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
func (row *SecretRow) Block() {
	if row.Held {
		row.Note = "El proyecto retuvo el cambio. Si es una falsa alarma, cuando la marquen repítelo."
	}
	row.Actions = nil
	row.Blocked = "La escribiste tú: la marca otra persona que mantenga el proyecto."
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
func (vm SecretsVM) Unread() string {
	if vm.UncheckedCount == 0 {
		return ""
	}
	list := strings.Join(vm.Unchecked, "; ")
	if more := int(vm.UncheckedCount) - len(vm.Unchecked); more > 0 {
		list += "; y " + strconv.Itoa(more) + " más"
	}
	return "Quedó sin revisar entero, porque el proyecto no lo entregó o trae demasiadas coincidencias: " + list + ". No lo des por revisado: míralo a mano."
}

// Progress dice hasta dónde se revisó.
func (vm SecretsVM) Progress() string {
	switch {
	case !vm.Detect && len(vm.Rows) == 0:
		return ""
	case !vm.Detect:
		return "Lo que se ve abajo se anotó antes y sigue anotado."
	case !vm.Scanned:
		return "Todavía no se revisó este proyecto. Empieza solo en unos minutos."
	}
	// Con sitios saltados no se dice «revisado»: se recorrió, y el aviso de abajo nombra lo que falta.
	verb, gap := "Revisado", ""
	if vm.UncheckedCount > 0 {
		verb, gap = "Recorrido", " Hay partes sin revisar."
	}
	tip := strconv.FormatInt(vm.ScannedTip, 10)
	if vm.HistoryLeft > 0 {
		return verb + " lo que entró hasta @" + tip + ". De la historia anterior queda por mirar desde @" +
			strconv.FormatInt(vm.HistoryLeft, 10) + " hacia atrás." + gap
	}
	return verb + " hasta @" + tip + ", historia incluida." + gap
}

// Skipped dice qué no se miró; vacío si se miró todo.
func (vm SecretsVM) Skipped() string {
	var parts []string
	if n := int(vm.SkippedBinary); n > 0 {
		parts = append(parts, vbase.Plural(n, "binario", "binarios"))
	}
	if n := int(vm.SkippedLarge); n > 0 {
		parts = append(parts, vbase.Plural(n, "de más de 1 MiB", "de más de 1 MiB"))
	}
	if n := int(vm.Deps); n > 0 {
		parts = append(parts, vbase.Plural(n, "de dependencias o generado", "de dependencias o generados"))
	}
	if len(parts) == 0 {
		return ""
	}
	return "Archivos que no se miraron, contados por versión: " + strings.Join(parts, ", ") + "."
}
