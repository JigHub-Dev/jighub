package mcpsrv

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Presupuesto de tokens: lo que dice la API (/api/v1/projects/{org}/{project}/token-budget). Solo se lee.

func registerTokenBudget(srv *mcp.Server, s *session) {
	add(srv, "get_token_budget", "Ver cuánto presupuesto de tokens queda", "Cuántos tokens quedan antes del freno en un proyecto. Míralo antes de algo largo. Solo una persona pone o levanta el presupuesto.", true, s.getTokenBudget)
}

type getTokenBudgetIn struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	textInput
}

func (s *session) getTokenBudget(ctx context.Context, in getTokenBudgetIn) (string, error) {
	path, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var out struct {
		Stopped   bool   `json:"stopped"`
		Reason    string `json:"reason"`
		Remaining *int64 `json:"remaining"`
		Data      []struct {
			Scope   string `json:"scope"`
			Agent   string `json:"agent"`
			Period  string `json:"period"`
			End     string `json:"period_end"`
			Limit   int64  `json:"limit"`
			Used    int64  `json:"used"`
			Stopped bool   `json:"stopped"`
			Applies bool   `json:"applies_to_you"`
		} `json:"data"`
	}
	if err := s.get(ctx, path+"/token-budget", &out); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	switch {
	case out.Stopped:
		t.line("Frenado. %s", out.Reason)
	case out.Remaining != nil:
		t.line("Te quedan %d tokens antes del freno.", *out.Remaining)
	default:
		t.line("No hay freno ni presupuesto tuyo que puedas ver en este proyecto.")
	}
	for _, b := range out.Data {
		who := "todo el proyecto"
		if b.Agent != "" {
			who = "agente " + b.Agent
		}
		state := ""
		if b.Stopped {
			state = ", frenado"
		}
		if !b.Applies {
			state += " (no te frena)"
		}
		t.line("%s: %d de %d (%s, el periodo acaba antes del %s)%s", who, b.Used, b.Limit, b.Period, b.End, state)
	}
	return t.finish(), nil
}
