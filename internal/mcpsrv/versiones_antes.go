package mcpsrv

// «Antes de publicar» en MCP: la lista de `get_release` con readiness y `publish_release` con close_milestone.

import (
	"context"
)

type releasePublishInput struct {
	releaseTalkInput
	CloseMilestone bool `json:"close_milestone,omitempty" jsonschema:"true: cerrar además el hito que se llama como la etiqueta; sus issues abiertas se quedan en él"`
}

func (s *session) publishRelease(ctx context.Context, in releasePublishInput) (string, error) {
	path, err := releasePath(in.Project, in.Tag)
	if err != nil {
		return "", err
	}
	path += "/publish"
	if in.CloseMilestone {
		path += "?close_milestone=true"
	}
	var v struct {
		releaseWritten
		MilestoneClosed string `json:"milestone_closed"`
		MilestoneError  string `json:"milestone_error"`
	}
	if err := s.post(ctx, path, nil, &v); err != nil {
		return "", err
	}
	t := &text{}
	t.line(s.dice("Publicada la %s"), v.releaseWritten.String())
	if v.MilestoneClosed != "" {
		t.line(s.dice("Hito cerrado: %s"), t.inline(v.MilestoneClosed, 120))
	}
	if v.MilestoneError != "" {
		t.line("%s", t.inline(v.MilestoneError, 300))
	}
	return t.finish(), nil
}

func (s *session) releaseReadiness(ctx context.Context, in releaseGetInput, path string) (string, error) {
	var v struct {
		Checks []struct {
			State string `json:"state"`
			Text  string `json:"text"`
		} `json:"checks"`
	}
	if err := s.get(ctx, path+"/readiness", &v); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(v.Checks) == 0 {
		t.line("Sin nada que avisar.")
	}
	for _, c := range v.Checks {
		t.line("- [%s] %s", enClaro(c.State), t.inline(c.Text, 500))
	}
	return t.finish(), nil
}
