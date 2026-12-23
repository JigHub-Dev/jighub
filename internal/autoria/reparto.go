package autoria

// De quién son las líneas de un archivo: la suma por agente de la autoría línea a línea
// (docs/diseno/HISTORIA-Y-ARBOL.md).

import (
	"cmp"
	"slices"
)

// MaxLineShares son los agentes que se nombran.
const MaxLineShares = 10

// LineShare es cuántas líneas de un archivo escribió un agente.
type LineShare struct {
	Agent string `json:"agent"`
	Lines int    `json:"lines"`
}

// LineShares ordena lo contado por agente, primero quien más líneas tiene; las líneas sin autor no cuentan.
func LineShares(byAgent map[string]int) []LineShare {
	var out []LineShare
	for agent, n := range byAgent {
		if agent != "" && n > 0 {
			out = append(out, LineShare{Agent: agent, Lines: n})
		}
	}
	slices.SortFunc(out, func(a, b LineShare) int { return cmp.Or(b.Lines-a.Lines, cmp.Compare(a.Agent, b.Agent)) })
	return out[:min(len(out), MaxLineShares)]
}
