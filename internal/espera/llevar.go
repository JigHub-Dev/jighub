package espera

// Lo que comparten «jh esperar llevada» y wait_for con for=backport: en qué quedó lo que se pidió de una propuesta, que llegue
// a troncos de versión al unirse (GET …/proposals/{n}/backports).

import (
	"fmt"
	"slices"
	"strings"
)

// Por qué terminó la espera de una llevada.
const (
	MotivoLlevada      = "carried"
	MotivoNoEntro      = "carry_failed"
	MotivoNadieLaPidio = "not_requested"
)

// PeticionDeTronco es un tronco pedido.
type PeticionDeTronco struct {
	Trunk  string `json:"trunk"`
	State  string `json:"state"` // waiting | done | held | failed
	As     uint64 `json:"as"`
	Reason string `json:"reason"`
}

// Llevada es lo que se mira de GET …/backports.
type Llevada struct {
	Proposal int    `json:"proposal"`
	MergedTx uint64 `json:"merged_tx"`
	InTrunks []struct {
		Trunk string `json:"trunk"`
	} `json:"in_trunks"`
	Requests []PeticionDeTronco `json:"requests"`
}

// Llevado se cumple cuando llegó a todo lo pedido (con tronco, solo a ese) y es imposible si algo no entró, si nadie lo pidió o
// si la propuesta se cerró sin unir. Los motivos del servidor van en Ajeno.
func Llevado(x Llevada, tronco string, cerrada bool) (Resultado, string) {
	if cerrada && x.MergedTx == 0 {
		return Resultado{Imposible: "la propuesta se cerró sin unir: no hay nada que llevar."}, MotivoCerrada // idioma: no
	}
	var llegaron, faltan, retenidas, fallidas, porque []string
	for _, r := range x.Requests {
		if tronco != "" && r.Trunk != tronco {
			continue
		}
		switch r.State {
		case "done":
			if r.As > 0 {
				llegaron = append(llegaron, fmt.Sprintf("%s (@%d)", r.Trunk, r.As))
			} else {
				llegaron = append(llegaron, r.Trunk)
			}
			continue
		case "failed":
			fallidas = append(fallidas, r.Trunk)
		case "held":
			retenidas = append(retenidas, r.Trunk)
		default:
			faltan = append(faltan, r.Trunk)
		}
		if r.Reason != "" {
			porque = append(porque, r.Trunk+": "+r.Reason)
		}
	}
	ajeno := strings.Join(porque, "; ")
	switch {
	case len(fallidas) > 0:
		return Resultado{Imposible: "no entró en " + strings.Join(fallidas, ", ") + ": hay que arreglarlo y volver a pedirlo.", Ajeno: ajeno}, MotivoNoEntro // idioma: no
	case len(faltan)+len(retenidas) > 0:
		falta := "que llegue a " + strings.Join(append(slices.Clone(faltan), retenidas...), ", ") // idioma: no
		if x.MergedTx == 0 {
			falta = "que la propuesta entre en principal y llegue a " + strings.Join(faltan, ", ") // idioma: no
		}
		if len(retenidas) > 0 {
			falta += "; en " + strings.Join(retenidas, ", ") + " tienen que aprobar una zona protegida" // idioma: no
		}
		return Resultado{Falta: falta, Ajeno: ajeno}, MotivoPendiente
	case len(llegaron) > 0:
		return Resultado{Hecho: "llegó a " + strings.Join(llegaron, ", ") + "."}, MotivoLlevada // idioma: no
	case tronco == "":
		return Resultado{Imposible: "nadie pidió llevarla a ningún tronco de versión."}, MotivoNadieLaPidio // idioma: no
	}
	for _, t := range x.InTrunks {
		if t.Trunk == tronco {
			return Resultado{Hecho: tronco + " ya la tiene."}, MotivoLlevada // idioma: no
		}
	}
	return Resultado{Imposible: "nadie pidió llevarla a " + tronco + "."}, MotivoNadieLaPidio // idioma: no
}

// PropuestaAbierta es lo que se mira de GET …/proposals/{n} para saber si todavía puede entrar.
type PropuestaAbierta struct {
	Number            int    `json:"number"`
	State             string `json:"state"`
	Version           int    `json:"version"`
	AwaitsRunApproval bool   `json:"awaits_run_approval"`
	Chain             *struct {
		Failed string `json:"failed"`
	} `json:"chain"`
	Checks []struct {
		Name  string `json:"name"`
		State string `json:"state"`
	} `json:"checks"`
}

// Punto es una entrada de «items» de GET …/proposals/{n}/missing.
type Punto struct {
	Key      string `json:"key"`
	State    string `json:"state"`
	Title    string `json:"title"`
	Action   string `json:"action"`
	Optional bool   `json:"optional"`
}

// Opinion es una entrada de «verdicts» de GET …/proposals/{n}/verdicts.
type Opinion struct {
	Version int    `json:"version"`
	Verdict string `json:"verdict"`
	Counts  bool   `json:"counts"`
}

// Atasco dice, para quien espera algo que pasa al unirse, si una propuesta sin unir ya no puede entrar sin que alguien la toque:
// por los mismos motivos, y en el mismo orden, que acaban «esperar propuesta». Sin nada en Imposible, puede seguir sola.
func Atasco(p PropuestaAbierta, puntos []Punto, opiniones []Opinion) Resultado {
	if p.State != "open" && p.State != "draft" {
		return Resultado{}
	}
	const asi = "la propuesta no puede entrar así; " // idioma: no
	for _, o := range opiniones {
		if o.Verdict == "request_changes" && o.Counts && o.Version == p.Version {
			return Resultado{Imposible: asi + "piden cambios.", Motivo: MotivoPidenCambios}
		}
	}
	var fallan, pendientes, bloquea, claves []string
	for _, k := range p.Checks {
		switch k.State {
		case "fail":
			fallan = append(fallan, k.Name)
		case "pending":
			pendientes = append(pendientes, k.Name)
		}
	}
	faltan := 0
	for _, n := range puntos {
		if n.State == "done" || n.Optional || n.Key == "merger" {
			continue
		}
		faltan++
		// Los cambios pedidos se miran arriba; un tronco congelado u horario se abre solo.
		if n.State == "blocked" && n.Key != "changes" && n.Key != "frozen" {
			bloquea = append(bloquea, strings.TrimSpace(n.Title+". "+n.Action))
			claves = append(claves, n.Key)
		}
	}
	switch {
	case len(fallan) > 0:
		return Resultado{Imposible: asi + "fallan comprobaciones.", Ajeno: strings.Join(fallan, ", "), Motivo: MotivoFalla}
	case len(bloquea) > 0:
		return Resultado{Imposible: asi + "está bloqueada.", Ajeno: strings.Join(bloquea, " "), Motivo: Bloqueo(claves)} // idioma: no
	}
	motivo, por := SinAvance(Abierta{Borrador: p.State == "draft", SinAprobar: p.AwaitsRunApproval,
		CadenaFallida: p.Chain != nil && p.Chain.Failed != "", Pendientes: pendientes, Faltan: faltan})
	if motivo != "" {
		return Resultado{Imposible: asi + por, Motivo: motivo}
	}
	return Resultado{}
}
