package mcpsrv

// Hitos de organización en MCP. Todo lo decide /api/v1: project.land en cada proyecto para escribir.

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type orgMilestonesInput struct {
	Org   string `json:"org" jsonschema:"la organización"`
	State string `json:"state,omitempty" jsonschema:"open (por omisión), closed o all"`
	textInput
}

type orgMilestoneSaveInput struct {
	Org         string   `json:"org" jsonschema:"la organización"`
	Action      string   `json:"action" jsonschema:"create, edit, close o reopen"`
	Title       string   `json:"title" jsonschema:"el título del hito (o del nuevo, al crear)"`
	NewTitle    *string  `json:"new_title,omitempty" jsonschema:"solo con edit"`
	Description *string  `json:"description,omitempty" jsonschema:"descripción en markdown"`
	DueOn       *string  `json:"due_on,omitempty" jsonschema:"fecha AAAA-MM-DD; vacía la quita"`
	Projects    []string `json:"projects,omitempty" jsonschema:"nombres cortos de proyecto; obligatorio al crear; sin ellos, todos los que tienen ese hito y puedes cambiar"`
	DryRun      bool     `json:"dry_run,omitempty" jsonschema:"solo decir en qué proyectos cambiaría y en cuáles fallaría, sin escribir"`
	idemInput
}

type orgMilestoneSheet struct {
	Title      string  `json:"title"`
	State      string  `json:"state"`
	DueOn      *string `json:"due_on"`
	DueDiffers bool    `json:"due_differs"`
	Open       int     `json:"open_issues"`
	Closed     int     `json:"closed_issues"`
	Percent    int     `json:"percent"`
	Overdue    bool    `json:"overdue"`
	Projects   []struct {
		Project string  `json:"project"`
		State   string  `json:"state"`
		DueOn   *string `json:"due_on"`
		Open    int     `json:"open_issues"`
		Closed  int     `json:"closed_issues"`
	} `json:"projects"`
}

func registerOrgMilestones(srv *mcp.Server, s *session) {
	add(srv, "list_org_milestones", "Hitos de la organización", "Los hitos de sus proyectos juntos por título, con el avance sumado y el de cada proyecto.", true, s.listOrgMilestones)
	addCreate(srv, "save_org_milestone", "Hito en varios proyectos", "Crea, cambia, cierra o reabre el mismo hito en varios proyectos de una organización. Pide project.land en cada uno. Sin projects, antes llámala con dry_run.", s.saveOrgMilestone)
}

func orgMilestonesPath(org string) (string, error) {
	org = strings.TrimSpace(org)
	if org == "" || org == "." || org == ".." || strings.ContainsAny(org, "/?#%") {
		return "", errors.New("«org» es el nombre de la organización")
	}
	return "/api/v1/orgs/" + url.PathEscape(org) + "/milestones", nil
}

func (s *session) listOrgMilestones(ctx context.Context, in orgMilestonesInput) (string, error) {
	path, err := orgMilestonesPath(in.Org)
	if err != nil {
		return "", err
	}
	if in.State != "" {
		path += "?state=" + url.QueryEscape(in.State)
	}
	var v struct {
		Milestones []orgMilestoneSheet `json:"milestones"`
		Truncated  bool                `json:"truncated"`
	}
	if err := s.get(ctx, path, &v); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(v.Milestones) == 0 {
		t.line("No hay hitos.")
	}
	due := func(d *string) string {
		if d == nil {
			return ""
		}
		return ", para el " + *d
	}
	if len(v.Milestones) > 0 {
		t.open()
	}
	for _, m := range v.Milestones {
		state := ""
		if m.State == "closed" {
			state = ", cerrado"
		} else if m.Overdue {
			state = ", vencido"
		}
		if m.DueDiffers {
			state += " (no todos los proyectos tienen la misma fecha)"
		}
		t.line("- %s: %d %% (%d abiertas, %d cerradas%s%s)", t.inline(m.Title, 100), m.Percent, m.Open, m.Closed, due(m.DueOn), state)
		for _, p := range m.Projects {
			closed := ""
			if p.State == "closed" {
				closed = ", cerrado"
			}
			t.line("    %s: %d abiertas, %d cerradas%s%s", t.inline(p.Project, 60), p.Open, p.Closed, due(p.DueOn), closed)
		}
	}
	if len(v.Milestones) > 0 {
		t.close()
	}
	if v.Truncated {
		t.line("Hay más proyectos de los que caben.")
	}
	return t.finish(), nil
}

func (s *session) saveOrgMilestone(ctx context.Context, in orgMilestoneSaveInput) (string, error) {
	path, err := orgMilestonesPath(in.Org)
	if err != nil {
		return "", err
	}
	body := map[string]any{"action": in.Action, "title": in.Title}
	if in.NewTitle != nil {
		body["new_title"] = *in.NewTitle
	}
	if in.Description != nil {
		body["description"] = *in.Description
	}
	if in.DueOn != nil {
		body["due_on"] = *in.DueOn
	}
	if len(in.Projects) > 0 {
		body["projects"] = in.Projects
	}
	if in.DryRun {
		body["dry_run"] = true
	}
	var out struct {
		Done []struct {
			Project string `json:"project"`
			URL     string `json:"url"`
		} `json:"done"`
		Unchanged []string `json:"unchanged"`
		Failed    []struct {
			Project string `json:"project"`
			Message string `json:"message"`
		} `json:"failed"`
		DryRun bool `json:"dry_run"`
	}
	if err := s.post(ctx, path, body, &out); err != nil {
		return "", err
	}
	var done []string
	for _, d := range out.Done {
		done = append(done, d.Project)
	}
	msg := "No se cambió ningún proyecto."
	if len(done) > 0 {
		msg = "Hecho en " + strings.Join(done, ", ") + "."
	}
	if out.DryRun {
		msg = "Simulacro: no se cambió nada."
		if len(done) > 0 {
			msg += " Cambiaría en " + strings.Join(done, ", ") + "."
		}
	}
	for _, d := range out.Done {
		if d.URL != "" {
			msg += "\n" + oneLine(d.Project+" "+d.URL, 300)
		}
	}
	if len(out.Unchanged) > 0 {
		msg += " Ya estaban así: " + strings.Join(out.Unchanged, ", ") + "."
	}
	for _, f := range out.Failed {
		if out.DryRun {
			msg += "\nFallaría en " + f.Project + ": " + f.Message
		} else {
			msg += "\nNo se pudo en " + f.Project + ": " + f.Message
		}
	}
	if len(out.Failed) > 0 && len(out.Done)+len(out.Unchanged) == 0 && !out.DryRun {
		return "", errors.New(msg)
	}
	return msg, nil
}
