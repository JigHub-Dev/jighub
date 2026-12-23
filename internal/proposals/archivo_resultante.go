package proposals

// Un archivo entero tal como queda con una propuesta, para quien la revisa (API, jh y MCP). Sale de lo guardado: no lee de jig.

import (
	"context"

	"jighub/internal/store"
)

// Resulting es un archivo de la versión actual de una propuesta.
type Resulting struct {
	Path, OldPath, Op string
	Executable        bool
	Purged            bool   // la copia se liberó: no hay contenido que enseñar
	Content           []byte // nil si la versión lo borra, lo lleva a otra ruta o Purged
}

// ResultingFile es path como queda con la versión actual de pr; found es false si la versión no lo toca. Si path es el nombre
// de antes de un renombrado, Path dice el de ahora. Quien llama ya comprobó que se ve la propuesta y aparta la memoria con
// ReserveView.
func (s *Service) ResultingFile(ctx context.Context, pr Proposal, path string) (out Resulting, found bool, err error) {
	r, err := s.q.GetProposalRevision(ctx, store.GetProposalRevisionParams{ProposalID: pr.ID, Rev: int32(pr.Rev)})
	if err != nil {
		return out, false, err
	}
	rows, err := s.q.ListProposalChangesFull(ctx, r.ID)
	if err != nil {
		return out, false, err
	}
	var row, moved *store.ProposalChange
	for i := range rows {
		switch {
		case rows[i].Op == "rename" && rows[i].OldPath == path:
			moved = &rows[i]
		case rows[i].Path == path:
			row = &rows[i]
		}
	}
	// El nombre de antes lleva además su borrado: se dice a dónde fue, salvo que otro archivo ocupe la ruta.
	if moved != nil && (row == nil || row.Op == "delete") {
		row = moved
	}
	if row == nil {
		return out, false, nil
	}
	out = Resulting{Path: row.Path, OldPath: row.OldPath, Op: row.Op, Executable: row.Executable, Purged: row.PurgedBytes != nil}
	if row.Path == path && row.Op != "delete" && !out.Purged {
		out.Content = row.NewContent
	}
	return out, true, nil
}
