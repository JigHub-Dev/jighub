package cargar

import (
	"context"

	"jighub/internal/proposals"
	"jighub/internal/resumenrev"
	"jighub/internal/store"
	"jighub/internal/symbols"
)

// Since resume lo que cambió de la versión from a la actual de pr, con las mismas señales: sobre ese tramo y no sobre la
// propuesta entera. Un archivo que además cambió el tronco va con Mixed. why dice por qué no se puede comparar: entonces no hay
// resumen. from es de 1 a la versión actual; con la actual sale vacío.
func Since(ctx context.Context, jd JD, props *proposals.Service, p store.Project, pr proposals.Proposal, from int) (out resumenrev.ReviewDigest, why string, err error) {
	var sides []proposals.VersionSide
	if from != pr.Rev {
		sides, why, err = props.CompareSides(ctx, p, pr, from, maxRead, symbols.MaxBytes, maxBytes)
		if err != nil || why != "" {
			return out, why, err
		}
	}
	files := make([]resumenrev.File, len(sides))
	for i, c := range sides {
		f := resumenrev.File{Path: c.Path, OldPath: c.OldPath, Op: c.Op, Added: c.Added, Removed: c.Removed, Binary: c.Binary,
			Old: c.Before, New: c.After, Mixed: c.Mixed, Uncounted: c.Note == proposals.NotComparedNote}
		switch {
		case c.Missing != "":
			f.Unread = c.Missing
		case c.Unread:
			f.Unread = whyUnread + " o pasa de los topes (60 archivos, 8 MB, 1 MB cada uno)" // idioma: no
		}
		files[i] = f
	}
	if out, err = overProposal(ctx, jd, p, pr.BaseTx, files); err != nil {
		return resumenrev.ReviewDigest{}, "", err
	}
	out.Proposal, out.Version, out.Since, out.BaseTx = pr.Number, pr.Rev, from, pr.BaseTx
	return out, "", nil
}
