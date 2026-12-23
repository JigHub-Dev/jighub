package mcpsrv

// issue_flow: cómo va el flujo de issues de un proyecto. Es GET /stats/issue-flow, solo para miembros.

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type issueFlowInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Days    int    `json:"days,omitempty" jsonschema:"7, 30 o 90 días; 30 si no se dice"`
}

type issueFlowWait struct {
	Count  int64  `json:"count"`
	Median *int64 `json:"median_seconds"`
	P90    *int64 `json:"p90_seconds"`
}

func (w issueFlowWait) line(what string) string {
	if w.Median == nil || w.P90 == nil {
		return what + ": sin datos"
	}
	d := func(s int64) string { return (time.Duration(s) * time.Second).String() }
	return fmt.Sprintf("%s: mediana %s, p90 %s (de %d)", what, d(*w.Median), d(*w.P90), w.Count)
}

func registerIssueFlow(srv *mcp.Server, s *session) {
	add(srv, "issue_flow", "Flujo de issues", "Cuánto se abre y se cierra, cuánto se tarda, quién cierra y qué se acumula abierto en un proyecto. Solo miembros.", true, s.issueFlow)
}

func (s *session) issueFlow(ctx context.Context, in issueFlowInput) (string, error) {
	path, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	path += "/stats/issue-flow"
	if in.Days > 0 {
		path += "?days=" + strconv.Itoa(in.Days)
	}
	var out struct {
		Days   int   `json:"days"`
		Opened int64 `json:"opened"`
		Closed struct {
			Total      int64 `json:"total"`
			Resolved   int64 `json:"resolved"`
			NotPlanned int64 `json:"not_planned"`
			Duplicate  int64 `json:"duplicate"`
			ByChange   int64 `json:"by_change"`
			ByPeople   int64 `json:"by_people"`
			ByAgents   int64 `json:"by_agents"`
		} `json:"closed"`
		Reopened   int64 `json:"reopened"`
		Unanswered int64 `json:"unanswered"`
		Open       struct {
			Total      int64 `json:"total"`
			Unassigned int64 `json:"unassigned"`
			Under7     int64 `json:"under_7_days"`
			Under30    int64 `json:"from_7_to_30_days"`
			Under90    int64 `json:"from_30_to_90_days"`
			Over90     int64 `json:"over_90_days"`
		} `json:"open"`
		ToClose    issueFlowWait `json:"time_to_close"`
		ToResponse issueFlowWait `json:"time_to_first_response"`
		Closers    []struct {
			Name     string `json:"name"`
			Agent    bool   `json:"agent"`
			Closed   int64  `json:"closed"`
			Resolved int64  `json:"resolved"`
		} `json:"closers"`
		Weeks []struct {
			Week   string `json:"week"`
			Opened int64  `json:"opened"`
			Closed int64  `json:"closed"`
		} `json:"weeks"`
	}
	if err := s.get(ctx, path, &out); err != nil {
		return "", err
	}
	c, o := out.Closed, out.Open
	lines := []string{
		fmt.Sprintf("Últimos %d días: %d abiertos y %d cerrados (%d resueltos, %d descartados, %d duplicados; %d por un cambio; %d por personas y %d por agentes). Reaperturas: %d.",
			out.Days, out.Opened, c.Total, c.Resolved, c.NotPlanned, c.Duplicate, c.ByChange, c.ByPeople, c.ByAgents, out.Reopened),
		fmt.Sprintf("Abiertos ahora: %d (%d sin responsable); %d de menos de 7 días, %d de 7 a 30, %d de 30 a 90 y %d de más de 90. De lo abierto en el periodo, %d sin respuesta.",
			o.Total, o.Unassigned, o.Under7, o.Under30, o.Under90, o.Over90, out.Unanswered),
		out.ToClose.line("De abierto a resuelto"),
		out.ToResponse.line("Hasta la primera respuesta"),
	}
	if len(out.Closers) > 0 {
		lines = append(lines, "Quién cerró más:")
		for _, x := range out.Closers {
			who := oneLine(x.Name, 60)
			if x.Agent {
				who += " (agente)"
			}
			lines = append(lines, fmt.Sprintf("- %s: %d (%d resueltos)", who, x.Closed, x.Resolved))
		}
	}
	if len(out.Weeks) > 0 {
		lines = append(lines, "Por semanas (abiertos/cerrados):")
		for _, w := range out.Weeks {
			lines = append(lines, fmt.Sprintf("- %s: %d/%d", oneLine(w.Week, 10), w.Opened, w.Closed))
		}
	}
	return strings.Join(lines, "\n"), nil
}
