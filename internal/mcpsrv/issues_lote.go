package mcpsrv

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// bulk_issues: el mismo cambio en varios issues, o moverlos juntos a otro proyecto. Es POST /issues/bulk, con sus permisos.

type bulkIssuesInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Numbers []int  `json:"numbers,omitempty" jsonschema:"hasta 100 números de issue; o plan"`
	Plan    int    `json:"plan,omitempty" jsonschema:"en vez de numbers: lo que cuelga de este issue (todo un plan). queue toma lo abierto sin sub-issues abiertos"`
	Action  string `json:"action" jsonschema:"close, reopen, label, unlabel, assign, unassign, milestone, status, type, estimate, due_on, parent, blocked_by, queue o dequeue (solo token de persona) o transfer"`
	Value   string `json:"value,omitempty" jsonschema:"close: resolved o not_planned; label: nombre; assign: handle; milestone: título; status: todo, doing o review; type; estimate: puntos o talla; due_on: AAAA-MM-DD; parent, blocked_by: número; queue: alta, normal o baja; transfer: proyecto. Vacío quita"`
	DryRun  bool   `json:"dry_run,omitempty" jsonschema:"solo decir qué cambiaría y qué fallaría, sin escribir (no vale con parent, blocked_by, queue ni dequeue)"`
}

func registerIssueBulk(srv *mcp.Server, s *session) {
	add(srv, "bulk_issues", "Cambiar varios issues", "El mismo cambio en hasta 100 issues (por sus números, o con plan en todo lo que cuelga de uno), o transferirlos (si el destino es público, lo serán). Pide project.land (también en el destino); la cola, además una persona. Antes de un cambio grande o de transferir, llámala con dry_run.", false, s.bulkIssues)
}

func (s *session) bulkIssues(ctx context.Context, in bulkIssuesInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var out struct {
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
	body := map[string]any{"numbers": in.Numbers, "action": in.Action, "value": in.Value}
	if in.Plan != 0 {
		body["plan"] = in.Plan
	}
	if in.DryRun {
		body["dry_run"] = true
	}
	if err := s.post(ctx, base+"/issues/bulk", body, &out); err != nil {
		return "", err
	}
	list := func(ns []int) string {
		parts := make([]string, len(ns))
		for i, n := range ns {
			parts[i] = "#" + strconv.Itoa(n)
		}
		return strings.Join(parts, " ")
	}
	if out.DryRun {
		lines := []string{"Simulacro: no se cambió nada."}
		if len(out.Transfers) > 0 {
			for _, m := range out.Transfers {
				line := "#" + strconv.Itoa(m.Number) + " pasaría a " + out.Project + " con " + strconv.Itoa(m.Comments) + " comentarios."
				if len(m.LostLabels) > 0 {
					line += " Pierde las etiquetas " + strings.Join(m.LostLabels, ", ") + "."
				}
				if m.LostMilestone != "" {
					line += " Pierde el hito " + m.LostMilestone + "."
				}
				lines = append(lines, line)
			}
		} else if len(out.Done) > 0 {
			lines = append(lines, "Cambiarían: "+list(out.Done))
		}
		if len(out.Skipped) > 0 {
			lines = append(lines, "Ya están así: "+list(out.Skipped))
		}
		for _, f := range out.Failed {
			lines = append(lines, "Fallaría #"+strconv.Itoa(f.Number)+": "+f.Message)
		}
		return strings.Join(lines, "\n"), nil
	}
	var lines []string
	if len(out.Moved) > 0 {
		var moved []string
		for _, m := range out.Moved {
			moved = append(moved, "#"+strconv.Itoa(m.From)+" → "+out.Project+"#"+strconv.Itoa(m.Number))
		}
		lines = append(lines, "Movidos: "+strings.Join(moved, ", "))
	} else if len(out.Done) > 0 {
		lines = append(lines, "Cambiados: "+list(out.Done))
	}
	if len(out.Skipped) > 0 {
		lines = append(lines, "Ya estaban así: "+list(out.Skipped))
	}
	for _, f := range out.Failed {
		lines = append(lines, "Falló #"+strconv.Itoa(f.Number)+": "+f.Message)
	}
	if n := len(out.Failed); n > 0 {
		if len(out.Done)+len(out.Skipped)+len(out.Moved) == 0 {
			return "", errors.New(strings.Join(append([]string{"No se cambió ninguno."}, lines...), "\n"))
		}
		lines = append([]string{"Fallaron " + strconv.Itoa(n) + " (abajo): repite solo con esos, lo demás ya quedó."}, lines...)
	}
	if len(lines) == 0 {
		return s.dice("No cambió nada."), nil
	}
	return strings.Join(lines, "\n"), nil
}
