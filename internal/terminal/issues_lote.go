package terminal

// El mismo cambio en varios issues, o moverlos juntos a otro proyecto (POST /issues/bulk).

import (
	"net/http"
	"strconv"
	"strings"
)

// loteAccion traduce la acción escrita a la de la API; valorFijo manda sobre --valor.
var loteAccion = map[string]struct{ accion, valorFijo string }{
	"cerrar":        {"close", "resolved"},
	"descartar":     {"close", "not_planned"},
	"reabrir":       {"reopen", ""},
	"etiquetar":     {"label", ""},
	"desetiquetar":  {"unlabel", ""},
	"asignar":       {"assign", ""},
	"desasignar":    {"unassign", ""},
	"hito":          {"milestone", ""},
	"estado":        {"status", ""},
	"tipo":          {"type", ""},
	"estimacion":    {"estimate", ""},
	"vence":         {"due_on", ""},
	"padre":         {"parent", ""},
	"bloqueado-por": {"blocked_by", ""},
	"encolar":       {"queue", ""},
	"desencolar":    {"dequeue", ""},
	"mover":         {"transfer", ""},
}

type loteRespuesta struct {
	Done    []int `json:"done"`
	Skipped []int `json:"skipped"`
	Failed  []struct {
		Number  int    `json:"number"`
		Message string `json:"message"`
	} `json:"failed"`
	Project string `json:"project"`
	Moved   []struct {
		From   int `json:"from"`
		Number int `json:"number"`
	} `json:"moved"`
	DryRun    bool `json:"dry_run"`
	Transfers []struct {
		Number        int      `json:"number"`
		Comments      int      `json:"comments"`
		LostLabels    []string `json:"lost_labels"`
		LostMilestone string   `json:"lost_milestone"`
	} `json:"transfers"`
}

func numeros(ns []int) string {
	partes := make([]string, len(ns))
	for i, n := range ns {
		partes[i] = "#" + strconv.Itoa(n)
	}
	return strings.Join(partes, " ")
}

func (p *peticion) issueLote() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	var nums []uint64
	var plan uint64
	lista := p.args[1]
	if v, ok := strings.CutPrefix(lista, "plan:"); ok {
		if plan, err = numero(strings.TrimPrefix(v, "#"), "El plan"); err != nil {
			return err
		}
		lista = ""
	}
	for _, v := range strings.Split(lista, ",") {
		if v = strings.TrimPrefix(strings.TrimSpace(v), "#"); v == "" {
			continue
		}
		n, err := numero(v, "Cada issue")
		if err != nil {
			return err
		}
		nums = append(nums, n)
	}
	a, hay := loteAccion[p.args[2]]
	if !hay {
		return uso("La acción es cerrar, descartar, reabrir, etiquetar, desetiquetar, asignar, desasignar, hito, estado, tipo, estimacion, vence, padre, bloqueado-por, encolar, desencolar o mover.")
	}
	valor := p.valores["valor"]
	if a.valorFijo != "" {
		valor = a.valorFijo
	}
	cuerpo := map[string]any{"numbers": nums, "action": a.accion, "value": valor}
	if plan != 0 {
		cuerpo = map[string]any{"plan": plan, "action": a.accion, "value": valor}
	}
	if p.marcas["simular"] {
		cuerpo["dry_run"] = true
	}
	return enBloque(p, http.MethodPost, base+"/issues/bulk", nil, cuerpo, func(r loteRespuesta) {
		cambiados, iguales, fallo := p.tr("Cambiados"), p.tr("Ya estaban así"), p.tr("Falló")
		if r.DryRun {
			p.di("Simulacro: no se cambió nada.")
			cambiados, iguales, fallo = p.tr("Cambiarían"), p.tr("Ya están así"), p.tr("Fallaría")
		}
		if len(r.Transfers) > 0 {
			for _, m := range r.Transfers {
				pierde := ""
				if len(m.LostLabels) > 0 {
					pierde += p.tr(" Pierde las etiquetas ") + linea(strings.Join(m.LostLabels, ", ")) + "."
				}
				if m.LostMilestone != "" {
					pierde += p.tr(" Pierde el hito ") + linea(m.LostMilestone) + "."
				}
				p.di("#%d pasaría a %s con %d comentarios.%s", m.Number, linea(r.Project), m.Comments, pierde)
			}
		} else if len(r.Moved) > 0 {
			for _, m := range r.Moved {
				p.di("#%d es ahora %s#%d.", m.From, linea(r.Project), m.Number)
			}
		} else if len(r.Done) > 0 {
			p.di("%s: %s.", cambiados, numeros(r.Done))
		}
		if len(r.Skipped) > 0 {
			p.di("%s: %s.", iguales, numeros(r.Skipped))
		}
		for _, f := range r.Failed {
			p.di("%s #%d: %s", fallo, f.Number, linea(f.Message))
		}
	})
}
