package mcpsrv

import (
	"context"
	"net/http"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type proposalMilestoneInput struct {
	Project  string `json:"project" jsonschema:"org/proyecto"`
	Proposal int    `json:"proposal" jsonschema:"número de la propuesta"`
	// Milestone: sin él solo se lee.
	Milestone *string `json:"milestone,omitempty" jsonschema:"título o id del hito; cadena vacía lo quita; sin este campo dice cuál tiene"`
}

func registerProposalMilestone(srv *mcp.Server, s *session) {
	add(srv, "set_proposal_milestone", "Hito de una propuesta", "Pone o quita (vacío) el hito de una propuesta; sin milestone dice cuál tiene. Pide project.land.", false, s.setProposalMilestone)
}

func (s *session) setProposalMilestone(ctx context.Context, in proposalMilestoneInput) (string, error) {
	path, err := proposalPath(in.Project, in.Proposal)
	if err != nil {
		return "", err
	}
	var out struct {
		Milestone *struct {
			Title string `json:"title"`
			State string `json:"state"`
		} `json:"milestone"`
	}
	if in.Milestone == nil {
		err = s.get(ctx, path, &out)
	} else {
		err = s.call(ctx, http.MethodPut, path+"/milestone", map[string]any{"milestone": *in.Milestone}, &out)
	}
	if err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	name := in.Project + "#" + strconv.Itoa(in.Proposal)
	switch {
	case out.Milestone == nil:
		t.line(s.dice("%s no tiene hito."), name)
	case out.Milestone.State == "closed":
		t.line(s.dice("%s está en el hito «%s» (cerrado)."), name, t.inline(out.Milestone.Title, 80))
	default:
		t.line(s.dice("%s está en el hito «%s»."), name, t.inline(out.Milestone.Title, 80))
	}
	return t.finish(), nil
}
