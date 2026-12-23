package mcpsrv

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// GET /stats/review: cuánto se mira lo que entra. Solo para miembros.

type reviewMetricsInput struct {
	Project   string `json:"project" jsonschema:"org/proyecto"`
	Days      int    `json:"days,omitempty" jsonschema:"7, 30 (por defecto) o 90"`
	CSV       bool   `json:"csv,omitempty" jsonschema:"devolverlo en CSV"`
	restInput        // corte.go
}

func (s *session) reviewMetrics(ctx context.Context, in reviewMetricsInput) (string, error) {
	path, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	path += "/stats/review?days=" + strconv.Itoa(in.Days)
	if in.CSV {
		return s.cuttableFile(ctx, path+"&format=csv", statsCSVMax, "el archivo", "pide menos días")
	}
	type wait struct {
		Count   int    `json:"count"`
		Seconds *int64 `json:"median_seconds"`
		P90     *int64 `json:"p90_seconds"`
	}
	type group struct {
		Authors string `json:"authors"`
		Lands   struct {
			Entered    int  `json:"entered"`
			Before     int  `json:"reviewed_before"`
			After      int  `json:"reviewed_after"`
			AgentsOnly int  `json:"agents_only"`
			Unreviewed int  `json:"unreviewed"`
			First      wait `json:"time_to_first_human_review"`
		} `json:"lands"`
		Proposals struct {
			Opened   int  `json:"opened"`
			Reviewed int  `json:"reviewed_by_person"`
			Merged   int  `json:"merged"`
			NoPerson int  `json:"merged_without_person"`
			First    wait `json:"time_to_first_human_review"`
			Approval wait `json:"time_to_approval"`
			Merge    wait `json:"time_to_merge"`
			Agent    wait `json:"time_to_first_agent_review"`
		} `json:"proposals"`
	}
	var out struct {
		Days      int     `json:"days"`
		Truncated bool    `json:"truncated"`
		Totals    group   `json:"totals"`
		ByAuthor  []group `json:"by_author"`
		Skips     struct {
			Check  int `json:"entered_without_check"`
			Freeze int `json:"entered_during_freeze"`
			Passes int `json:"freeze_passes"`
			Waits  int `json:"deployment_waits_skipped"`
		} `json:"skipped_rules"`
		ByWeek []struct {
			Since  time.Time `json:"since"`
			Opened int       `json:"opened"`
			First  wait      `json:"time_to_first_human_review"`
			Merge  wait      `json:"time_to_merge"`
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
	}
	if err := s.get(ctx, path, &out); err != nil {
		return "", err
	}
	median := func(w wait) string {
		if w.Seconds == nil {
			return "sin datos"
		}
		out := "mediana " + strconv.FormatInt(*w.Seconds, 10) + " s"
		if w.P90 != nil {
			out += ", p90 " + strconv.FormatInt(*w.P90, 10) + " s"
		}
		return out + " (" + strconv.Itoa(w.Count) + ")"
	}
	t := &text{}
	t.line("Revisión de los últimos %d días. La de un agente se cuenta aparte; la del propio autor no cuenta.", out.Days)
	for _, g := range append([]group{out.Totals}, out.ByAuthor...) {
		l, p := g.Lands, g.Proposals
		t.line("%s:", t.inline(g.Authors, 20))
		t.line("- cambios entrados %d: vistos por una persona antes %d, después %d; solo por agentes %d; sin revisar %d; hasta la primera revisión, %s",
			l.Entered, l.Before, l.After, l.AgentsOnly, l.Unreviewed, median(l.First))
		t.line("- propuestas abiertas %d: con revisión de una persona %d (%s); hasta aprobar, %s; unidas %d, sin que una persona las mirara %d",
			p.Opened, p.Reviewed, median(p.First), median(p.Approval), p.Merged, p.NoPerson)
		t.line("- hasta unir, %s; hasta la primera revisión de un agente, %s", median(p.Merge), median(p.Agent))
	}
	for _, w := range out.ByWeek {
		t.line("Semana desde %s: abiertas %d; primera revisión, %s; hasta unir, %s.", w.Since.UTC().Format("2006-01-02"), w.Opened, median(w.First), median(w.Merge))
	}
	e := out.Waiting
	t.line("Abiertas y listas hoy: %d. Esperan a personas %d, a agentes %d, a nadie en concreto %d.", e.Open, e.People, e.Agents, e.Nobody)
	roles := map[string]string{"zone": "aprobación de una zona protegida", "author": "cambios del autor", "reviewer": "revisión de",
		"merge": "que alguien la una", "anyone": "que alguien la revise"}
	kinds := map[string]string{"person": "persona", "agent": "agente"}
	for _, p := range e.Proposals {
		var on []string
		for _, w := range p.On {
			s := roles[w.Role]
			if w.Who != "" {
				s += " @" + t.inline(w.Who, 60)
			}
			if k := kinds[w.Kind]; k != "" {
				s += " (" + k + ")"
			}
			on = append(on, s+" desde "+w.Since.UTC().Format("2006-01-02 15:04"))
		}
		t.line("- #%d %s, de @%s: espera %s", p.Number, t.inline(p.Title, 200), t.inline(p.Author, 60), strings.Join(on, "; "))
	}
	if e.Truncated {
		t.line("Solo se miraron las propuestas abiertas más antiguas.")
	}
	t.line("Reglas saltadas: sin check %d, durante una congelación %d, pases concedidos %d, esperas de despliegue saltadas %d.",
		out.Skips.Check, out.Skips.Freeze, out.Skips.Passes, out.Skips.Waits)
	if out.Truncated {
		t.line("Recortado: hay más de lo que se lee de una vez.")
	}
	return t.finish(), nil
}
