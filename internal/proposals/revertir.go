package proposals

// Proponer que se deshaga una propuesta ya unida. «Revertir» (internal/revert) entra directo y pide `project.land`; esto abre una
// propuesta con lo contrario de lo que aquella puso, para que pase por la misma revisión que cualquiera y la pueda pedir quien
// solo propone. La unión de cada archivo es la del `revert` de jig: tres vías con lo que dejó el cambio como base, lo de antes a
// un lado y la punta al otro, así que lo que entró después se conserva.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/trunks"
	"jighub/internal/udiff"
)

// undoFile decide cómo queda un archivo al deshacer: before es lo de antes del cambio, after lo que dejó y now la punta.
// change=false: la punta ya está como antes. ok=false: choca.
func undoFile(ctx context.Context, before, after, now file) (want file, change, ok bool) {
	switch {
	case now.same(before):
		return now, false, true
	case now.same(after):
		return before, true, true
	}
	if !before.exists || !after.exists || !now.exists || isBinary(before.content) || isBinary(after.content) || isBinary(now.content) {
		return file{}, false, false
	}
	merged, clean := udiff.Merge3(ctx, string(after.content), string(before.content), string(now.content))
	if !clean {
		return file{}, false, false
	}
	want = file{content: []byte(merged), exec: now.exec, exists: true}
	if before.exec != after.exec {
		want.exec = before.exec
	}
	return want, !want.same(now), true
}

// ProposeRevert abre una propuesta que deshace la propuesta unida number. reason es el porqué y puede ir vacío.
func (s *Service) ProposeRevert(ctx context.Context, p store.Project, u store.User, number int, reason string) (Proposal, error) {
	if err := s.TakesNew(ctx, p); err != nil {
		return Proposal{}, err
	}
	if err := s.braked(ctx, p, u.ID, u.Kind); err != nil {
		return Proposal{}, err
	}
	pr, err := s.Get(ctx, p, number)
	if err != nil {
		return Proposal{}, err
	}
	if pr.State != StateMerged || pr.MergedTx == 0 {
		return Proposal{}, fail("Solo se puede deshacer una propuesta ya unida.")
	}
	if pr.Trunk != trunks.Principal {
		return Proposal{}, fail("Desde aquí solo se deshace lo que entró en principal.")
	}
	// Antes de leer nada de jig: la petición cuenta y se mira si la cuenta puede proponer.
	var in Input
	if err := s.Admit(ctx, p, u, &in); err != nil {
		return Proposal{}, err
	}
	if err := s.checkPolicy(ctx, p, u); err != nil {
		return Proposal{}, err
	}
	if pr.MergedTx <= 1 {
		return Proposal{}, fail("@%d es el primer cambio del proyecto: no hay un estado anterior al que volver.", pr.MergedTx)
	}
	parent := pr.MergedTx - 1 // el tronco es lineal
	diff, err := s.jig.DiffRange(ctx, p.JigdProject, parent, pr.MergedTx, "", true)
	if err != nil {
		return Proposal{}, err
	}
	var paths []string
	for _, f := range diff.Files {
		if f.Note == "carpeta vacía" {
			continue
		}
		paths = append(paths, f.Path)
		if f.OldPath != "" && f.OldPath != f.Path {
			paths = append(paths, f.OldPath)
		}
	}
	slices.Sort(paths)
	paths = slices.Compact(paths)
	lim := CurrentLimits()
	if len(paths) > 2*lim.Files {
		return Proposal{}, tooManyFiles(len(paths))
	}
	ctx, release, err := reserve(ctx, min(max(len(paths), 1)*unknownSize(), lim.Total))
	if err != nil {
		return Proposal{}, err
	}
	defer release()
	lr, err := s.jig.Log(ctx, p.JigdProject, 0, 0, 1)
	if err != nil {
		return Proposal{}, err
	}
	diffCtx, cancel := context.WithTimeout(ctx, maxDiffTime)
	defer cancel()
	var clashes []string
	loaded := 0
	for _, path := range paths {
		before, err := s.fileAt(ctx, loaded, p.JigdProject, parent, path)
		if err != nil {
			return Proposal{}, err
		}
		after, err := s.fileAt(ctx, loaded, p.JigdProject, pr.MergedTx, path)
		if err != nil {
			return Proposal{}, err
		}
		now, err := s.fileAt(ctx, loaded, p.JigdProject, lr.Tip, path)
		if err != nil {
			return Proposal{}, err
		}
		want, change, ok := undoFile(diffCtx, before, after, now)
		switch {
		case !ok:
			clashes = append(clashes, path)
		case change:
			in.Files = append(in.Files, FileInput{Path: path, Content: want.content, Executable: want.exec, SetMode: true, Delete: !want.exists})
			if loaded += len(want.content); loaded > lim.Total {
				return Proposal{}, fail("Deshacer #%d pasa de los %s que admite una propuesta: hazlo por partes con «jig revert».", number, size(int64(lim.Total)))
			}
		}
	}
	if len(clashes) > 0 {
		return Proposal{}, fail("No se puede deshacer sola: lo que entró después de @%d tocó lo mismo en %s. No se creó nada. Corrige esos archivos a mano sobre la punta.",
			pr.MergedTx, strings.Join(clashes, ", "))
	}
	if len(in.Files) == 0 {
		return Proposal{}, fail("No hay nada que deshacer: el tronco ya no tiene lo que puso la propuesta #%d.", number)
	}
	in.BaseTx = lr.Tip
	in.Title = undoTitle(number, pr.Title)
	in.Body = fmt.Sprintf("Deshace la propuesta #%d, que entró como @%d.", number, pr.MergedTx)
	if reason = strings.TrimSpace(reason); reason != "" {
		in.Body = reason + "\n\n" + in.Body
	}
	return s.Create(ctx, p, u, in)
}

// recordUndo apunta que pr, unida como @tx, deshace otra: los issues que aquella cerró se reabren como con una reversión de jig.
// Del título solo se saca cuál dice deshacer; su diff tiene que ser el contrario. Un fallo no deshace la unión: se apunta.
func (s *Service) recordUndo(ctx context.Context, p store.Project, pr Proposal, tx uint64) {
	number, ok := releases.UndoTitle(pr.Title)
	if !ok || pr.Trunk != trunks.Principal {
		return
	}
	err := func() error {
		orig, err := s.q.GetProposal(ctx, store.GetProposalParams{ProjectID: p.ID, Number: int32(number)})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil || orig.State != StateMerged || orig.MergedTx == nil || uint64(*orig.MergedTx) >= tx {
			return err
		}
		ctx := jigd.WithTrunk(ctx, "")
		before, err := s.jig.DiffAll(ctx, p.JigdProject, uint64(*orig.MergedTx))
		if err != nil {
			return err
		}
		after, err := s.jig.DiffAll(ctx, p.JigdProject, tx)
		if err != nil || !releases.Inverse(before, after) {
			return err
		}
		return s.q.AddProposalUndo(ctx, store.AddProposalUndoParams{ProposalID: pr.ID, ProjectID: p.ID, Tx: int64(tx), OfTx: *orig.MergedTx})
	}()
	if err != nil {
		slog.Warn("propuestas: no se pudo apuntar lo que deshace", "proyecto", p.Slug, "propuesta", pr.Number, "tx", tx, "error", err)
	}
}

// undoTitle es «Deshacer #N: título», dentro de lo que admite un título y sin las palabras de cierre del original: deshacerlo no
// vuelve a cerrar sus issues.
func undoTitle(number int, title string) string {
	r := []rune(fmt.Sprintf("Deshacer #%d: %s", number, issues.SinCierres(title)))
	if len(r) > MaxTitle {
		r = append(r[:MaxTitle-1], '…')
	}
	return string(r)
}
