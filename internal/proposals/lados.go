package proposals

import (
	"context"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Side es un archivo de la versión actual, como era en su base y como queda (nil si no está).
type Side struct {
	Path          string
	Before, After []byte
}

// Sides devuelve, de la versión actual, los archivos que keep acepta, antes y después, con el @N del que salió. Para analizar
// qué toca la propuesta (internal/usos): lo que no se puede leer, se borró o pasa de los topes se cuenta en omitted.
func (s *Service) Sides(ctx context.Context, p store.Project, pr Proposal, keep func(path string) bool, maxFiles, maxFile, maxTotal int) (base uint64, out []Side, omitted int, err error) {
	r, err := s.q.GetProposalRevision(ctx, store.GetProposalRevisionParams{ProposalID: pr.ID, Rev: int32(pr.Rev)})
	if err != nil {
		return 0, nil, 0, err
	}
	rows, err := s.q.ListProposalChangesFull(ctx, r.ID)
	if err != nil {
		return 0, nil, 0, err
	}
	held, total := 0, 0
	for i := range rows {
		held += len(rows[i].NewContent) + len(rows[i].Diff)
	}
	// Para jig, 0 es la punta. Un proyecto en duda o desenlazado puede tener hoy en ese nombre el código de otro.
	unreadable := r.BaseTx <= 0 || p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil
	for _, c := range rows {
		was := c.Path
		if c.OldPath != "" {
			was = c.OldPath
		}
		if !keep(c.Path) && !keep(was) {
			continue
		}
		if len(out) >= maxFiles || total >= maxTotal || c.PurgedBytes != nil || len(c.NewContent) > maxFile || unreadable && c.Op != "add" {
			omitted++
			continue
		}
		var before []byte
		if c.Op != "add" {
			b, _, there, err := s.readHolding(jigd.WithTrunk(ctx, jigd.Principal), held+total, p.JigdProject, uint64(r.BaseTx), was)
			if err != nil {
				return 0, nil, 0, err
			}
			if !there || hashOf(b) != c.BaseHash || len(b) > maxFile {
				omitted++
				continue
			}
			before = b
			if before == nil {
				before = []byte{}
			}
		}
		var after []byte
		if c.Op != "delete" {
			after = c.NewContent
			if after == nil {
				after = []byte{}
			}
		}
		total += len(before)
		// Un renombre es un borrado y un alta, como en el índice del tronco.
		if was != c.Path && c.Op != "add" {
			out = append(out, Side{Path: was, Before: before}, Side{Path: c.Path, After: after})
			continue
		}
		out = append(out, Side{Path: c.Path, Before: before, After: after})
	}
	return uint64(r.BaseTx), out, omitted, nil
}
