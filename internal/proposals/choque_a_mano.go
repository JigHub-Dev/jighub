package proposals

// Cuando principal avanzó y la propuesta choca, lo que hace falta para resolverlo a mano: a dónde fue un archivo renombrado,
// las dos versiones entre marcas para el editor y el aviso de la versión nueva que dejaría un archivo como antes de que
// principal lo cambiara.

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/udiff"
)

// whereItWent dice, de lo que choca porque principal ya no lo tiene, a dónde lo renombró. Si jig no contesta se queda el
// porqué general.
func (s *Service) whereItWent(ctx context.Context, p store.Project, base uint64, m *mergePlan) {
	if !slices.ContainsFunc(m.items, func(it planItem) bool { return it.gone }) || base == 0 || base >= m.tip {
		return
	}
	var d jigd.Diff
	err := tope.Heavy.Await(ctx, waitWeight(0), func() (err error) {
		d, err = s.jig.DiffRange(ctx, p.JigdProject, base, m.tip, "", true)
		return err
	})
	if err != nil {
		slog.WarnContext(ctx, "propuestas: no se pudo ver a dónde fue lo que principal ya no tiene", "proyecto", p.ID, "error", err)
		return
	}
	for i := range m.items {
		it := &m.items[i]
		if !it.gone {
			continue
		}
		src := it.change.Path
		if it.change.Op == "rename" {
			src = it.change.OldPath
		}
		if j := slices.IndexFunc(d.Files, func(f jigd.FileDiff) bool { return f.OldPath == src && f.Path != src }); j >= 0 {
			it.to, it.say = d.Files[j].Path, says1(textos.RevisionUnionChoqueRenombrado, d.Files[j].Path)
		}
	}
}

// byHand prepara para el editor un archivo de texto que choca: junta lo de la propuesta con lo que principal tiene ahora (en el
// nombre nuevo, si lo renombró) y, donde los dos cambiaron las mismas líneas, deja las dos versiones entre marcas. clean dice
// que no quedó nada que elegir. Lo que no sabe juntar (binarios, borrados, renombres de la propuesta) lo deja como estaba.
func (s *Service) byHand(ctx context.Context, p store.Project, pr Proposal, tip uint64, it planItem, loaded int, f *FileContent) (clean bool) {
	c := it.change
	if it.gone && it.to == "" {
		f.Gone = true
		return false
	}
	// Una encadenada se apoya en lo que aún no está en principal: su base no se lee de un @N.
	if pr.Below != 0 || c.Binary || c.ModeOnly() || (c.Op != "modify" && c.Op != "add") {
		return false
	}
	path := c.Path
	if it.to != "" {
		path = it.to
	}
	var was []byte
	if c.Op == "modify" {
		b, _, there, err := s.readHolding(ctx, loaded, p.JigdProject, pr.BaseTx, c.Path)
		if err != nil || !there || hashOf(b) != c.BaseHash {
			return false
		}
		was = b
	}
	now, _, there, err := s.readHolding(ctx, loaded+len(was), p.JigdProject, tip, path)
	if err != nil || !there || isBinary(now) {
		return false
	}
	merged, ok := udiff.Merge3(ctx, string(was), string(now), string(c.content))
	if !ok {
		theirs, mine := markLabels(ctx, tip, pr.Number)
		if merged, ok = udiff.Merge3Marked(ctx, string(was), string(now), string(c.content), theirs, mine); !ok {
			return false
		}
		f.Marked = true
	}
	f.Path, f.Content = path, []byte(merged)
	if it.to != "" {
		f.MovedFrom = c.Path
	}
	return !f.Marked
}

// OnTip es un archivo de la versión actual puesto sobre la punta de ahora, para bajarlo, resolverlo y volver a subirlo.
type OnTip struct {
	FileContent
	Tip      uint64
	Unmerged bool // no se pudo juntar: Content es el de la propuesta, sin lo que entró después
}

// FileOnTip da el de `path` (también por el nombre que tenía antes de que principal lo renombrara); false si la versión no lo toca.
func (s *Service) FileOnTip(ctx context.Context, p store.Project, pr Proposal, path string) (out OnTip, found bool, err error) {
	ctx, release, err := s.ReserveView(ctx, pr)
	if err != nil {
		return out, false, err
	}
	defer release()
	m, _, err := s.plan(ctx, p, pr)
	if err != nil {
		return out, false, err
	}
	out.Tip = m.tip
	loaded := 0
	for _, it := range m.items {
		loaded += len(it.change.content)
	}
	for _, it := range m.items {
		if it.change.Path != path && it.to != path {
			continue
		}
		out.FileContent = FileContent{Path: it.change.Path, Content: it.change.content, Delete: it.change.Op == "delete"}
		switch it.action {
		case actWrite:
			out.Content = it.content
		case actClash:
			out.Unmerged = !s.byHand(ctx, p, pr, m.tip, it, loaded, &out.FileContent) && !out.Marked && !out.Gone
		}
		return out, true, nil
	}
	return out, false, nil
}

const (
	markStart = "<<<<<<< original @"
	markEnd   = ">>>>>>> "
)

// markLabels son los nombres de los dos lados de un choque: lo de principal en tip y lo de la propuesta.
func markLabels(ctx context.Context, tip uint64, number int) (theirs, mine string) {
	return fmt.Sprintf("original @%d", tip), textos.RevisionUnionMarcaPropuesta.T(ctx, number)
}

// hasClashMarks dice si el texto aún lleva las marcas que puso byHand.
func hasClashMarks(content []byte) bool {
	open := false
	for line := range strings.Lines(string(content)) {
		switch {
		case strings.HasPrefix(line, markStart):
			open = true
		case open && strings.HasPrefix(line, markEnd):
			if rest := line[len(markEnd):]; strings.HasPrefix(rest, "propuesta #") || strings.HasPrefix(rest, "proposal #") { // idioma: no (se busca en los dos)
				return true
			}
		}
	}
	return false
}

// undoesLookBack es cuántas versiones anteriores se miran para el aviso de abajo.
const undoesLookBack = 5

// checkUndoes es el nombre de la comprobación de la versión que desharía lo que principal cambió.
const checkUndoes = "deshace"

// undoes compara por huellas la versión actual con las anteriores hechas sobre un principal más viejo. reverted son los
// archivos que principal cambió y la versión deja como los dejaba aquella, sin ese cambio; recreated, los que principal quitó
// y la versión vuelve a crear.
func (s *Service) undoes(ctx context.Context, pr Proposal) (reverted, recreated []string, err error) {
	if pr.Rev < 2 {
		return nil, nil, nil
	}
	cur, err := s.Files(ctx, pr, pr.Rev)
	if err != nil {
		return nil, nil, err
	}
	for rev := pr.Rev - 1; rev >= max(1, pr.Rev-undoesLookBack); rev-- {
		r, err := s.q.GetProposalRevision(ctx, store.GetProposalRevisionParams{ProposalID: pr.ID, Rev: int32(rev)})
		if err != nil {
			return nil, nil, err
		}
		if uint64(r.BaseTx) >= pr.BaseTx {
			continue
		}
		old, err := s.Files(ctx, pr, rev)
		if err != nil {
			return nil, nil, err
		}
		for _, c := range cur {
			i := slices.IndexFunc(old, func(o Change) bool { return o.Path == c.Path })
			if i < 0 {
				continue
			}
			switch o := old[i]; {
			case c.Op == "modify" && o.Op == "modify" && o.NewHash == c.NewHash && o.BaseHash != c.BaseHash:
				reverted = append(reverted, c.Path)
			case c.Op == "add" && o.Op == "modify":
				recreated = append(recreated, c.Path)
			}
		}
	}
	slices.Sort(reverted)
	slices.Sort(recreated)
	return slices.Compact(reverted), slices.Compact(recreated), nil
}

// undoesCheck es el aviso de undoes; false si no hay nada que avisar. No impide unir: puede ser lo que se quiere.
func (s *Service) undoesCheck(ctx context.Context, pr Proposal) (Check, bool) {
	reverted, recreated, err := s.undoes(ctx, pr)
	if err != nil {
		slog.WarnContext(ctx, "propuestas: no se pudo comparar con las versiones anteriores", "propuesta", pr.Number, "error", err)
		return Check{}, false
	}
	var detail saying
	if len(reverted) > 0 {
		detail = says1(textos.RevisionUnionDeshaceCambios, strings.Join(reverted, ", "))
	}
	if len(recreated) > 0 {
		again := says1(textos.RevisionUnionVuelveACrear, strings.Join(recreated, ", "))
		if detail == nil {
			detail = again
		} else {
			detail = followedBy(detail, again)
		}
	}
	if detail == nil {
		return Check{}, false
	}
	return trunkCheck(checkUndoes, "fail", textos.RevisionUnionDeshaceTitulo, detail), true
}
