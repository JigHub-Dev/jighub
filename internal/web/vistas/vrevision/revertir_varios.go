package vrevision

import (
	"context"
	"fmt"
	"jighub/internal/revert"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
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
	// Request dice que es del deshacer de un pedido, donde no hay selección ni lote; Queued, que aún le toca su turno.
	Request, Queued bool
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
func variosFileOp(ctx context.Context, op string) string {
	switch op {
	case "add":
		return textos.RevisionPropuestasSeBorra.T(ctx)
	case "delete":
		return textos.RevisionPropuestasVuelve.T(ctx)
	}
	return textos.RevisionPropuestasVuelveAComoEstabaCorto.T(ctx)
}

// variosState es la marca de un @N en la vista previa y en el resultado.
func variosState(ctx context.Context, st VariosStep, done bool) (label, tone string) {
	if st.Queued {
		return textos.PedidoEnTurno.T(ctx), "neutro"
	}
	switch st.State {
	case revert.StepRevert:
		switch {
		case len(st.Clashes) > 0:
			return textos.RevisionPropuestasChoca.T(ctx), "peligro"
		case st.Waits != 0:
			return textos.RevisionPropuestasEsperaraA.T(ctx, vbase.Txs(st.Waits)), "aviso"
		case len(st.Unknown) > 0:
			return textos.RevisionPropuestasNoSeSabeSiChoca.T(ctx), "aviso"
		case len(st.Zones) > 0:
			return textos.RevisionPropuestasQuedaraPorAprobar.T(ctx), "aviso"
		}
		return textos.RevisionPropuestasEntraLimpio.T(ctx), "ok"
	case revert.StepAlready:
		return textos.RevisionPropuestasYaRevertido.T(ctx), "neutro"
	case revert.StepCancels:
		return textos.RevisionPropuestasSeAnulan.T(ctx), "neutro"
	case revert.StepPending:
		return textos.RevisionPropuestasEsperaAprobacion.T(ctx), "aviso"
	case revert.StepRefused:
		return textos.RevisionPropuestasNoSePuede.T(ctx), "peligro"
	case revert.StepReverted:
		return textos.RevisionPropuestasRevertido.T(ctx), "ok"
	case revert.StepFailed:
		return textos.RevisionPropuestasNoEntroCorto.T(ctx), "peligro"
	case revert.StepWaiting:
		return textos.RevisionPropuestasSinIntentar.T(ctx), "aviso"
	}
	if done {
		return textos.RevisionPropuestasSinIntentar.T(ctx), "aviso"
	}
	return st.State, "neutro"
}

// variosNote explica la marca en una frase.
func variosNote(ctx context.Context, st VariosStep, done bool) string {
	switch st.State {
	case revert.StepRevert:
		var out []string
		if len(st.Shared) > 0 {
			out = append(out, textos.RevisionPropuestasComparteAntes.T(ctx, variosList(st.Shared)))
		}
		if len(st.Unknown) > 0 {
			said := textos.RevisionPropuestasSobreNoSeSabe
			if st.Request {
				said = textos.PedidoSobreNoSeSabe
			}
			out = append(out, said.T(ctx, strings.Join(st.Unknown, ", ")))
		}
		if st.Waits != 0 {
			out = append(out, textos.RevisionPropuestasNoSeIntentara.T(ctx, vbase.Txs(st.Waits)))
		}
		return strings.Join(out, " ")
	case revert.StepAlready:
		if st.By != 0 {
			return textos.RevisionPropuestasLoRevirtio.T(ctx, vbase.Txs(st.By))
		}
		return textos.RevisionPropuestasTroncoYaNoTiene.T(ctx)
	case revert.StepCancels:
		return textos.RevisionPropuestasSeAnulanCon.T(ctx, vbase.Txs(st.By))
	case revert.StepPending:
		if done {
			return textos.RevisionPropuestasQuedoEsperando.T(ctx, vcodigo.PendingId(st.Approval))
		}
		return textos.RevisionPropuestasSuReversionEspera.T(ctx, vcodigo.PendingId(st.Approval))
	case revert.StepWaiting:
		return textos.RevisionPropuestasComparteConEspera.T(ctx, vbase.Txs(st.By))
	case revert.StepNotTried:
		if st.Note != "" || st.Request {
			return st.Note
		}
		return textos.RevisionPropuestasLoteSeParo.T(ctx, vbase.Txs(st.By))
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
func variosSummary(ctx context.Context, vm VariosDoneVM) string {
	out := []string{textos.RevisionPropuestasCambiosRevertidos.T(ctx, vm.Reverted)}
	if vm.Pending > 0 {
		out = append(out, textos.RevisionPropuestasNEsperando.T(ctx, vm.Pending))
	}
	if vm.Left > 0 {
		out = append(out, textos.RevisionPropuestasNSinRevertir.T(ctx, vm.Left))
	}
	return fmt.Sprintf("%s.", strings.Join(out, ", "))
}
