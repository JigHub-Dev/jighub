package mcpsrv

// La hoja de ruta en MCP. Todo lo decide /api/v1.

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type roadmapInput struct {
	Project string `json:"project,omitempty" jsonschema:"org/proyecto"`
	Org     string `json:"org,omitempty" jsonschema:"en vez de project, una organización: junta sus proyectos"`
	textInput
	restInput // corte.go
}

type roadmapGoal struct {
	Project    string  `json:"project"`
	Title      string  `json:"title"`
	DueOn      *string `json:"due_on"`
	State      string  `json:"state"`
	Open       int     `json:"open_issues"`
	Closed     int     `json:"closed_issues"`
	Percent    int     `json:"percent"`
	Version    string  `json:"version"`
	ForecastOn *string `json:"forecast_on"`
	Late       bool    `json:"late"`
	URL        string  `json:"url"`
}

type roadmapRelease struct {
	Project   string   `json:"project"`
	Tag       string   `json:"tag"`
	Title     string   `json:"title"`
	Tx        uint64   `json:"tx"`
	Changes   int      `json:"changes"`
	Tasks     int      `json:"tasks"`
	TaskNames []string `json:"task_names"`
}

type roadmapPeriod struct {
	Month      string           `json:"month"`
	Milestones []roadmapGoal    `json:"milestones"`
	Versions   []roadmapRelease `json:"versions"`
}

type roadmapSheet struct {
	Overdue  []roadmapGoal   `json:"overdue"`
	Upcoming []roadmapPeriod `json:"upcoming"`
	Undated  []roadmapGoal   `json:"undated"`
	Pending  []struct {
		Project   string   `json:"project"`
		SinceTag  string   `json:"since_tag"`
		SinceTx   uint64   `json:"since_tx"`
		Changes   int      `json:"changes"`
		Tasks     int      `json:"tasks"`
		TaskNames []string `json:"task_names"`
	} `json:"pending"`
	Delivered []roadmapPeriod `json:"delivered"`
	Truncated bool            `json:"truncated"`
}

func registerRoadmap(srv *mcp.Server, s *session) {
	add(srv, "get_roadmap", "Hoja de ruta", "Hitos en el tiempo, lo sin versión y lo de cada versión, de un proyecto u organización.", true, s.getRoadmap)
}

func (s *session) getRoadmap(ctx context.Context, in roadmapInput) (string, error) {
	org, project := strings.TrimSpace(in.Org), strings.TrimSpace(in.Project)
	if (org == "") == (project == "") {
		return "", errors.New("di «project» (organización/proyecto) u «org», uno de los dos")
	}
	var path string
	if project != "" {
		base, err := projectPath(project)
		if err != nil {
			return "", err
		}
		path = base + "/roadmap"
	} else {
		if org == "." || org == ".." || strings.Contains(org, "/") {
			return "", errors.New("«org» es el nombre de la organización")
		}
		path = "/api/v1/orgs/" + url.PathEscape(org) + "/roadmap"
	}
	var v roadmapSheet
	if err := s.get(ctx, path, &v); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.roadmap(v, org != "")
	return t.finish(), nil
}

func (t *text) roadmap(v roadmapSheet, many bool) {
	name := func(project, what string) string {
		if many {
			what = project + " · " + what
		}
		return t.inline(what, 140)
	}
	goals := func(list []roadmapGoal) {
		for _, m := range list {
			extra := ""
			if m.State == "closed" {
				extra += ", cerrado"
			}
			if m.DueOn != nil {
				extra += ", para el " + *m.DueOn
			}
			if m.ForecastOn != nil {
				extra += ", al ritmo actual " + *m.ForecastOn
				if m.Late {
					extra += " (no llega)"
				}
			}
			if m.Version != "" {
				extra += ", publicado como " + t.inline(m.Version, 60)
			}
			t.line("- %s: %d %% (%d abiertas, %d cerradas%s)", name(m.Project, m.Title), m.Percent, m.Open, m.Closed, extra)
		}
	}
	tasks := func(names []string) {
		if len(names) > 0 {
			t.line("  tareas: %s", t.inline(strings.Join(names, "; "), 300))
		}
	}
	if len(v.Overdue)+len(v.Upcoming)+len(v.Undated)+len(v.Pending)+len(v.Delivered) == 0 {
		t.line("No hay hitos ni versiones.")
		return
	}
	if len(v.Overdue) > 0 {
		t.line("Vencidos:")
		goals(v.Overdue)
	}
	for _, p := range v.Upcoming {
		t.line("Para %s:", p.Month)
		goals(p.Milestones)
	}
	if len(v.Undated) > 0 {
		t.line("Sin fecha:")
		goals(v.Undated)
	}
	for _, p := range v.Pending {
		t.line("En el tronco sin versión, desde %s (@%d): %d cambios, %d tareas", t.inline(p.SinceTag, 60), p.SinceTx, p.Changes, p.Tasks)
		tasks(p.TaskNames)
	}
	for _, p := range v.Delivered {
		t.line("Entregado en %s:", p.Month)
		for _, r := range p.Versions {
			t.line("- versión %s %s @%d: %d cambios, %d tareas", name(r.Project, r.Tag), t.inline(r.Title, 100), r.Tx, r.Changes, r.Tasks)
			tasks(r.TaskNames)
		}
		goals(p.Milestones)
	}
	if v.Truncated {
		t.line("Hay más de lo que cabe: se muestra lo más reciente.")
	}
}
