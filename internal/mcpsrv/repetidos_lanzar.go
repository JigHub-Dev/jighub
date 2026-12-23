package mcpsrv

// launch_recurring_issue: «jh repeticion lanzar» (POST …/recurring-issues/{id}/launch). Que sea una persona lo decide la API.

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type launchRecurringIssueIn struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	ID      string `json:"id" jsonschema:"el id que da list_recurring_issues"`
	idemInput
}

func registerRecurringLaunch(srv *mcp.Server, s *session) {
	addCreate(srv, "launch_recurring_issue", "Lanzar ahora una repetición", "Crea ya el issue (o el plan) de una repetición, sin mover su horario. Solo con el token de una persona: a un agente se le niega. No amontona: si ahora no toca, dice por qué.", s.launchRecurringIssue)
}

func (s *session) launchRecurringIssue(ctx context.Context, in launchRecurringIssueIn) (string, error) {
	path, err := recurringPath(in.Project, in.ID, true)
	if err != nil {
		return "", err
	}
	var out struct {
		Number int    `json:"number"`
		URL    string `json:"url"`
	}
	if err := s.post(ctx, path+"/launch", nil, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line("Lanzada: creado %s#%d.", in.Project, out.Number)
	if out.URL != "" {
		t.line("%s", t.inline(out.URL, 300))
	}
	return t.finish(), nil
}
