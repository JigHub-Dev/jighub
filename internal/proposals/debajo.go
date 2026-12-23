package proposals

import (
	"context"

	"jighub/internal/debajo"
	"jighub/internal/store"
)

// UnderWatch arma lo que hay que mirar debajo de la versión actual de pr: sus archivos desde su base, con sus líneas. ok=false
// si no va a principal. Sobre otra propuesta, las líneas están numeradas contra aquella: se miran los archivos enteros. Quien
// llama ya comprobó que puede ver el proyecto.
func (s *Service) UnderWatch(ctx context.Context, pr Proposal) (u *debajo.Watch, ok bool, err error) {
	if pr.Trunk != "" && pr.Trunk != "principal" || pr.BaseTx == 0 {
		return nil, false, nil
	}
	r, err := s.q.GetProposalRevision(ctx, store.GetProposalRevisionParams{ProposalID: pr.ID, Rev: int32(pr.Rev)})
	if err != nil {
		return nil, false, err
	}
	rows, err := s.q.ListProposalUnderDiffs(ctx, store.ListProposalUnderDiffsParams{RevisionID: r.ID, MaxBytes: debajo.MaxSignalDiff, Lim: debajo.MaxSignalFiles})
	if err != nil {
		return nil, false, err
	}
	files := make([]debajo.Mine, len(rows))
	for i, c := range rows {
		files[i] = debajo.Mine{Path: c.Path, OldPath: c.OldPath, Op: c.Op, Diff: c.Diff}
	}
	return debajo.WatchMine(uint64(r.BaseTx), files, pr.Below == 0), true, nil
}
