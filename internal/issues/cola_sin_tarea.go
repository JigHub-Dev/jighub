package issues

// Por qué quien pidió no recibió nada: cuántos de la cola esperan por cada motivo. Es la pregunta de quien tiene agentes
// parados. Los motivos son texto de jighub; los números, de issues que un miembro ve en la cola.

import (
	"context"
	"slices"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// idleNumbers es cuántos números de ejemplo acompañan a cada motivo.
const idleNumbers = 5

// Idle es un motivo por el que hay issues en la cola que no le tocan a quien pide.
type Idle struct {
	Reason  string
	Count   int
	Numbers []int
}

// WhyNot agrupa lo de la cola por el primer motivo que impide dárselo a t, del motivo más repetido al menos. Lo que no es del
// plan que pidió (Taker.Only) no cuenta. t ya pasó por Declared.
func WhyNot(items []QueueItem, t Taker) []Idle {
	var out []Idle
	at := map[string]int{}
	for _, i := range items {
		if t.Only != nil && !t.Only[i.Number] {
			continue
		}
		reason := i.whyNot(t)
		if reason == "" {
			continue
		}
		k, seen := at[reason]
		if !seen {
			k = len(out)
			at[reason] = k
			out = append(out, Idle{Reason: reason})
		}
		out[k].Count++
		if len(out[k].Numbers) < idleNumbers {
			out[k].Numbers = append(out[k].Numbers, i.Number)
		}
	}
	slices.SortStableFunc(out, func(a, b Idle) int { return b.Count - a.Count })
	return out
}

// blockKind es el primer motivo que impide dar un issue a quien pide.
type blockKind int

const (
	blockNone blockKind = iota
	blockTaken
	blockPaused
	blockPlanPaused
	blockChanged
	blockExhausted
	blockCapped
	blockAwaiting
	blockBlocked
	blockAsking
	blockReleased
	blockOthers
	blockParts
	blockNeeds
	blockFolders
	blockSize
	blockLevel
	blockRules
	blockClash
)

// blockMany es cada motivo dicho a quien pide, sobre varios issues.
var blockMany = map[blockKind]string{
	blockTaken:      "ya los tiene un agente",
	blockPaused:     "el reparto de la cola está pausado",
	blockPlanPaused: "son de un plan en pausa",
	blockChanged:    "cambió su texto: una persona que gestiona issues (no un agente) tiene que releerlos y volver a ponerlos, en la ficha de cada uno o con «jh cola poner <org/proyecto> <número>»",
	blockExhausted:  "agotaron sus intentos: esperan a una persona",
	blockCapped:     "pasaron su tope de tokens o de tiempo",
	blockAwaiting:   "entregados, esperando las pruebas",
	blockBlocked:    "bloqueados por otro issue abierto",
	blockAsking:     "esperan que una persona conteste una pregunta",
	blockReleased:   "los soltaste tú",
	blockOthers:     "asignados a otro",
	blockParts:      "repartidos: esperan sus sub-issues abiertos",
	blockNeeds:      "piden saber algo que no declaraste (can)",
	blockFolders:    "tocan carpetas que no declaraste (folders)",
	blockSize:       "son de una talla mayor que la tuya (max_size)",
	blockLevel:      "piden un nivel mayor que el tuyo (level)",
	blockRules:      "quedan fuera de las reglas que una persona puso a tu agente",
	blockClash:      "otro agente está en sus carpetas",
}

// misfitOne es lo que depende de quién pide, dicho de un issue y de uno o varios agentes. Lo demás frena a todos y ya lo dice
// Waiting.
var misfitOne = map[blockKind]idioma.Texto{
	blockReleased: textos.IssuesENoLeTocaSolto,
	blockNeeds:    textos.IssuesENoLeTocaSaber,
	blockFolders:  textos.IssuesENoLeTocaCarpetas,
	blockSize:     textos.IssuesENoLeTocaTalla,
	blockLevel:    textos.IssuesENoLeTocaNivel,
	blockRules:    textos.IssuesENoLeTocaReglas,
	blockClash:    textos.IssuesENoLeTocaChoque,
}

// Misfit dice por qué este issue no le toca a t por cómo es t; "" si no es por eso. t ya pasó por Declared.
func (i QueueItem) Misfit(t Taker) string { return i.MisfitIn(textos.IssuesEEspanol(), t) }

// MisfitIn es Misfit en el idioma de ctx.
func (i QueueItem) MisfitIn(ctx context.Context, t Taker) string {
	why, found := misfitOne[i.block(t)]
	if !found {
		return ""
	}
	return why.T(ctx)
}

// whyNot es block dicho a quien pide; "" si se lo podría llevar.
func (i QueueItem) whyNot(t Taker) string { return blockMany[i.block(t)] }

// block sigue las condiciones de takeable y fits, una a una.
func (i QueueItem) block(t Taker) blockKind {
	switch {
	case i.Holder != "":
		return blockTaken
	case i.Paused:
		return blockPaused
	case i.PlanPaused != 0:
		return blockPlanPaused
	case i.Changed:
		return blockChanged
	case i.Exhausted():
		return blockExhausted
	case i.Cap.Over():
		return blockCapped
	case i.Awaiting:
		return blockAwaiting
	case i.Blocked:
		return blockBlocked
	case i.Asking:
		return blockAsking
	case strings.EqualFold(i.ReleasedBy, t.Agent):
		return blockReleased
	case i.Others != "" && !strings.EqualFold(i.Others, t.Agent):
		return blockOthers
	case i.partsBusy(t.Agent):
		return blockParts
	case slices.ContainsFunc(i.Needs, func(n string) bool { return !slices.Contains(t.Can, n) }):
		return blockNeeds
	case len(t.Folders) > 0 && !foldersInside(i.Folders, t.Folders):
		return blockFolders
	case t.MaxSize > 0 && i.Size > t.MaxSize:
		return blockSize
	case i.Level > t.Level:
		return blockLevel
	case !i.fits(t):
		return blockRules
	case i.HeldByClash(t):
		return blockClash
	}
	return blockNone
}
