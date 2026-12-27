package terminal

import (
	"net/url"
	"strconv"
	"time"
)

// jh estadisticas revision: GET /stats/review, solo para miembros.
func (p *peticion) estadisticasRevision() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	if v, ok := p.valores["dias"]; ok {
		n, err := numero(v, "--dias")
		if err != nil || (n != 7 && n != 30 && n != 90) {
			return uso("--dias es 7, 30 o 90.")
		}
		q.Set("days", strconv.FormatUint(n, 10))
	}
	if p.marcas["csv"] {
		q.Set("format", "csv")
		return p.bajarCortable(base+"/stats/review", q, p.tr("Pide menos días con --dias 7."))
	}
	type espera struct {
		Count   int    `json:"count"`
		Seconds *int64 `json:"median_seconds"`
		P90     *int64 `json:"p90_seconds"`
	}
	type grupo struct {
		Authors string `json:"authors"`
		Lands   struct {
			Entered    int    `json:"entered"`
			Before     int    `json:"reviewed_before"`
			After      int    `json:"reviewed_after"`
			AgentsOnly int    `json:"agents_only"`
			Unreviewed int    `json:"unreviewed"`
			First      espera `json:"time_to_first_human_review"`
		} `json:"lands"`
		Proposals struct {
			Opened   int    `json:"opened"`
			Reviewed int    `json:"reviewed_by_person"`
			Merged   int    `json:"merged"`
			NoPerson int    `json:"merged_without_person"`
			First    espera `json:"time_to_first_human_review"`
			Approval espera `json:"time_to_approval"`
			Merge    espera `json:"time_to_merge"`
			Agent    espera `json:"time_to_first_agent_review"`
		} `json:"proposals"`
	}
	mediana := func(e espera) string {
		if e.Seconds == nil {
			return p.tr("sin datos")
		}
		out := (time.Duration(*e.Seconds) * time.Second).String()
		if e.P90 != nil {
			out += " (p90 " + (time.Duration(*e.P90) * time.Second).String() + ")"
		}
		return out
	}
	return leer(p, base+"/stats/review", q, func(x struct {
		Days      int     `json:"days"`
		Truncated bool    `json:"truncated"`
		Totals    grupo   `json:"totals"`
		ByAuthor  []grupo `json:"by_author"`
		Skips     struct {
			Check  int `json:"entered_without_check"`
			Freeze int `json:"entered_during_freeze"`
			Passes int `json:"freeze_passes"`
			Waits  int `json:"deployment_waits_skipped"`
		} `json:"skipped_rules"`
		ByWeek []struct {
			Since  time.Time `json:"since"`
			Opened int       `json:"opened"`
			First  espera    `json:"time_to_first_human_review"`
			Merge  espera    `json:"time_to_merge"`
		} `json:"by_week"`
		Waiting struct {
			Open      int  `json:"open"`
			People    int  `json:"on_people"`
			Agents    int  `json:"on_agents"`
			Nobody    int  `json:"on_nobody"`
			Truncated bool `json:"truncated"`
			Proposals []struct {
				Number int    `json:"number"`
				Title  string `json:"title"`
				Author string `json:"author"`
				On     []struct {
					Role  string    `json:"role"`
					Who   string    `json:"who"`
					Kind  string    `json:"kind"`
					Since time.Time `json:"since"`
				} `json:"waiting_on"`
			} `json:"proposals"`
		} `json:"waiting"`
	}) {
		p.di("Revisión de los últimos %d días. La de un agente se cuenta aparte; la del propio autor no cuenta.", x.Days)
		nombres := map[string]string{"total": "Total", "person": "De personas", "agent": "De agentes", "unlinked": p.tr("Sin cuenta enlazada")}
		for _, g := range append([]grupo{x.Totals}, x.ByAuthor...) {
			l, pr := g.Lands, g.Proposals
			p.di("\n%s:", linea(nombres[g.Authors]))
			p.di("  Cambios entrados %d: vistos por una persona antes %d, después %d; solo por agentes %d; sin revisar %d.",
				l.Entered, l.Before, l.After, l.AgentsOnly, l.Unreviewed)
			p.di("  Hasta la primera revisión tras entrar (mediana): %s.", mediana(l.First))
			p.di("  Propuestas abiertas %d, con revisión de una persona %d; unidas %d, sin que una persona las mirara %d.",
				pr.Opened, pr.Reviewed, pr.Merged, pr.NoPerson)
			p.di("  Mediana hasta la primera revisión: %s; hasta aprobar: %s.", mediana(pr.First), mediana(pr.Approval))
			p.di("  Hasta unir: %s; hasta la primera revisión de un agente: %s.", mediana(pr.Merge), mediana(pr.Agent))
		}
		if len(x.ByWeek) > 0 {
			p.di("\nPor semanas:")
		}
		for _, s := range x.ByWeek {
			p.di("  Desde %s: abiertas %d; primera revisión %s; hasta unir %s.", s.Since.UTC().Format("2006-01-02"), s.Opened, mediana(s.First), mediana(s.Merge))
		}
		e := x.Waiting
		p.di("\nAbiertas y listas hoy: %d. Esperan a personas %d, a agentes %d, a nadie en concreto %d.", e.Open, e.People, e.Agents, e.Nobody)
		papeles := map[string]string{"zone": p.tr("aprobación de una zona protegida"), "author": p.tr("cambios del autor"), "reviewer": p.tr("revisión de"),
			"merge": p.tr("que alguien la una"), "anyone": p.tr("que alguien la revise")}
		clases := map[string]string{"person": "persona", "agent": "agente"}
		for _, w := range e.Proposals {
			p.di("  #%d %s (de %s)", w.Number, linea(w.Title), linea(w.Author))
			for _, on := range w.On {
				s := papeles[on.Role]
				if on.Who != "" {
					s += " " + linea(on.Who)
				}
				if c := clases[on.Kind]; c != "" {
					s += " (" + c + ")"
				}
				p.di("    Espera %s desde %s.", s, fecha(on.Since))
			}
		}
		if e.Truncated {
			p.di("Solo se miraron las propuestas abiertas más antiguas.")
		}
		p.di("\nReglas saltadas: sin check %d, durante una congelación %d, pases concedidos %d, esperas de despliegue saltadas %d.",
			x.Skips.Check, x.Skips.Freeze, x.Skips.Passes, x.Skips.Waits)
		if x.Truncated {
			p.di("Recortado: hay más de lo que se lee de una vez.")
		}
	})
}
