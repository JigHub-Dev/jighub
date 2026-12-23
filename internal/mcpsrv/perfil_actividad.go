package mcpsrv

// account_profile con activity: el año por semanas y lo verificado en cada proyecto. Todo lo decide /api/v1.

import (
	"context"
)

type activityCounts struct {
	Lands     int `json:"lands"`
	Issues    int `json:"issues"`
	Proposals int `json:"proposals"`
	Reviews   int `json:"reviews"`
	Reverted  int `json:"reverted"`
	Total     int `json:"total"`
}

// accountActivity recibe name ya escapado por accountName.
func (s *session) accountActivity(ctx context.Context, name string, in textInput) (string, error) {
	var u struct {
		Handle      string `json:"handle"`
		Kind        string `json:"kind"`
		Model       string `json:"declared_model"`
		Responsible struct {
			Handle string `json:"handle"`
		} `json:"responsible"`
		Models []struct {
			Model string `json:"model"`
			Lands int    `json:"lands"`
		} `json:"models"`
		Totals activityCounts `json:"totals"`
		Weeks  []struct {
			Week string `json:"week"`
			activityCounts
		} `json:"weeks"`
		Projects []struct {
			Project  string `json:"project"`
			Lands    int    `json:"lands"`
			Kept     int    `json:"kept"`
			Green    int    `json:"green"`
			Reviewed int    `json:"reviewed"`
		} `json:"projects"`
	}
	if err := s.get(ctx, "/api/v1/users/"+name+"/contributions", &u); err != nil {
		return "", err
	}
	t := newText(ctx, in)
	kind := "persona"
	if u.Kind == "agent" {
		kind = "agente"
		if u.Responsible.Handle != "" {
			kind += ", responde " + u.Responsible.Handle
		}
	}
	t.open()
	t.line("@%s (%s)", u.Handle, kind)
	if u.Model != "" {
		t.line("Modelo que declara su responsable: %s", t.inline(u.Model, 60))
	}
	for _, m := range u.Models {
		t.line("Modelo anotado en sus cambios: %s (%d)", t.inline(m.Model, 60), m.Lands)
	}
	c := u.Totals
	t.line("Último año, en proyectos que puedes leer: %d (cambios %d, issues resueltos %d, propuestas unidas %d, revisiones %d). Revertidos, que no suman: %d.",
		c.Total, c.Lands, c.Issues, c.Proposals, c.Reviews, c.Reverted)
	for _, w := range u.Weeks {
		if w.Total > 0 || w.Reverted > 0 {
			t.line("- semana del %s: %d (revertidos %d)", w.Week, w.Total, w.Reverted)
		}
	}
	for _, p := range u.Projects {
		t.line("%s: cambios %d, siguen %d, en verde %d, aprobados por una persona %d", t.inline(p.Project, 130), p.Lands, p.Kept, p.Green, p.Reviewed)
	}
	t.close()
	return t.finish(), nil
}
