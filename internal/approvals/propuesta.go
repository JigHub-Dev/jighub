package approvals

import (
	"context"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// OwnProposal es Standing.Own para una propuesta que todavía no ha entrado: actor puso algo en ella (la subió, subió una versión,
// editó una sugerencia, escribió lo que trae de otro proyecto) por sí o por un agente suyo. La usa la revisión exigida: quien
// une no puede haber escrito.
func (s *Service) OwnProposal(ctx context.Context, p store.Project, actor authz.Actor, number int) (bool, error) {
	// Con ese motivo y esa aprobación, que no existen, la consulta busca solo por número de propuesta.
	rows, err := s.Q.ListProposalContributors(ctx, store.ListProposalContributorsParams{ProjectID: p.ID, Approval: noApproval, Numbers: []int32{int32(number)}, Motive: noApproval})
	if err != nil {
		return false, err
	}
	names := map[string]bool{}
	for _, r := range rows {
		addProposal(names, r.ByName, r.Note, r.Contributors)
	}
	var st Standing
	err = s.addNames(ctx, p, actor, names, 0, &st)
	return st.Own, err
}
