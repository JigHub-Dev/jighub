package vrevision

import (
	"fmt"
	"jighub/internal/revert"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
	"strconv"
	"strings"
)

func RevertManyLink(base string, txs []uint64) string {
	if len(txs) == 0 {
		return base + "/revertir-varios"
	}
	return base + "/revertir-varios?cambios=" + vbase.Qs(revert.FormatSelection(txs))
}

// VariosRecent es un cambio que se ofrece para marcar.
type VariosRecent struct {
	Tx            uint64
	Agent, Motive string
	Note          string // «revertido en @9», «reversión de @4»
	Checked       bool
	First         bool // el primer cambio no se revierte
}

// VariosStep es un @N del lote tal como se pinta.
type VariosStep struct {
	revert.Step
	Href, NewHref string
	Remove        string // la vista previa sin este
}

// RevertManyVM es la página de elegir, ver y confirmar.
type RevertManyVM struct {
	vbase.Page
	Project, Action, CancelHref string
	Text                        string // lo escrito: lo elegido que no está en la lista
	Recent                      []VariosRecent
	Alert                       string
	Steps                       []VariosStep
	Blocker                     string
	Ready                       int
	Selection                   string // la selección normalizada que se confirma
	With                        []uint64
	AddAll                      string // la selección más todo lo posterior que choca o no se sabe
	Zones                       []string
	Reason, Key, Seen           string
	// Deletes son los archivos que quita el lote: se enseñan antes de confirmar.
	Deletes []string
}

// VariosDoneVM es lo que pasó al confirmar.
type VariosDoneVM struct {
	vbase.Page
	Steps                                []VariosStep
	Reverted, Pending, Left              int
	AgainHref, ApprovalsHref, TroncoHref string
}

// variosFileOp dice qué le pasa a un archivo al revertir lo que hizo el cambio.
func variosFileOp(op string) string {
	switch op {
	case "add":
		return "se borra"
	case "delete":
		return "vuelve"
	}
	return "vuelve a como estaba"
}

// variosState es la marca de un @N en la vista previa y en el resultado.
func variosState(st VariosStep, done bool) (label, tone string) {
	switch st.State {
	case revert.StepRevert:
		switch {
		case len(st.Clashes) > 0:
			return "choca", "peligro"
		case st.Waits != 0:
			return "esperará a " + vbase.Txs(st.Waits), "aviso"
		case len(st.Unknown) > 0:
			return "no se sabe si choca", "aviso"
		case len(st.Zones) > 0:
			return "quedará por aprobar", "aviso"
		}
		return "entra limpio", "ok"
	case revert.StepAlready:
		return "ya estaba revertido", "neutro"
	case revert.StepCancels:
		return "se anulan", "neutro"
	case revert.StepPending:
		return "espera aprobación", "aviso"
	case revert.StepRefused:
		return "no se puede", "peligro"
	case revert.StepReverted:
		return "revertido", "ok"
	case revert.StepFailed:
		return "no entró", "peligro"
	case revert.StepWaiting:
		return "sin intentar", "aviso"
	}
	if done {
		return "sin intentar", "aviso"
	}
	return st.State, "neutro"
}

// variosNote explica la marca en una frase.
func variosNote(st VariosStep, done bool) string {
	switch st.State {
	case revert.StepRevert:
		var out []string
		if len(st.Shared) > 0 {
			out = append(out, "Comparte archivos con "+variosList(st.Shared)+", que se revierten antes.")
		}
		if len(st.Unknown) > 0 {
			out = append(out, "Sobre "+strings.Join(st.Unknown, ", ")+" jig no puede decir si chocará hasta que esos estén revertidos, porque también lo tocaron cambios que no has elegido. Si choca, el lote se para aquí.")
		}
		if st.Waits != 0 {
			out = append(out, "No se intentará mientras "+vbase.Txs(st.Waits)+" espere una aprobación.")
		}
		return strings.Join(out, " ")
	case revert.StepAlready:
		if st.By != 0 {
			return "Lo revirtió " + vbase.Txs(st.By) + ". No se vuelve a tocar."
		}
		return "El tronco ya no tiene lo que puso. No se toca."
	case revert.StepCancels:
		return "Con " + vbase.Txs(st.By) + " se anulan: uno revirtió al otro. No se toca ninguno."
	case revert.StepPending:
		if done {
			return "Toca una zona protegida y quedó esperando una aprobación" + vcodigo.PendingId(st.Approval) + ". Todavía no está revertido."
		}
		return "Su reversión ya espera una aprobación" + vcodigo.PendingId(st.Approval) + "."
	case revert.StepWaiting:
		return "Comparte archivos con " + vbase.Txs(st.By) + ", que espera una aprobación."
	case revert.StepNotTried:
		if st.Note != "" {
			return st.Note
		}
		return "El lote se paró en " + vbase.Txs(st.By) + "."
	}
	return st.Note
}

func variosList(list []uint64) string {
	parts := make([]string, len(list))
	for i, tx := range list {
		parts[i] = vbase.Txs(tx)
	}
	return strings.Join(parts, ", ")
}

// variosSummary es la frase de arriba del resultado.
func variosSummary(vm VariosDoneVM) string {
	out := []string{vbase.Plural(vm.Reverted, "cambio revertido", "cambios revertidos")}
	if vm.Pending > 0 {
		out = append(out, strconv.Itoa(vm.Pending)+" esperando aprobación")
	}
	if vm.Left > 0 {
		out = append(out, strconv.Itoa(vm.Left)+" sin revertir")
	}
	return fmt.Sprintf("%s.", strings.Join(out, ", "))
}
