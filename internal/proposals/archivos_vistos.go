package proposals

// Archivos vistos al revisar una propuesta: cada quien marca los suyos y nadie más los ve. Lo que se guarda es la huella del
// contenido (lo de antes y lo propuesto), así que una versión que cambia el archivo lo desmarca sola.

import (
	"context"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/review"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// maxViewedPaths es lo que se marca de una vez.
const maxViewedPaths = 1000

// FileHash identifica lo que trae una propuesta en un archivo.
func FileHash(c Change) string {
	return review.DiffHash(review.FileDiff{Op: c.Op, Path: c.Path, OldPath: c.OldPath, Note: c.BaseHash + ":" + c.NewHash + ":" + strconv.FormatBool(c.Executable)})
}

// ViewedFile es un archivo de una versión y si quien mira lo tiene visto tal como está.
type ViewedFile struct {
	Path, Hash string
	Viewed     bool
}

// ViewedFiles son los archivos de la versión rev (0: la actual) con la marca de user. version es la versión que se miró.
func (s *Service) ViewedFiles(ctx context.Context, p store.Project, pr Proposal, rev int, user uuid.UUID) (files []ViewedFile, version int, err error) {
	if rev == 0 {
		rev = pr.Rev
	}
	if rev < 1 || rev > pr.Rev {
		return nil, 0, diTexto2(textos.RevisionAgentesVistosSinVersion, pr.Number, rev)
	}
	all, err := s.Files(ctx, pr, rev)
	if err != nil {
		return nil, 0, err
	}
	rows, err := s.q.ListProposalFileViews(ctx, store.ListProposalFileViewsParams{UserID: user, ProjectID: p.ID, Number: int32(pr.Number)})
	if err != nil {
		return nil, 0, err
	}
	seen := make(map[string]string, len(rows))
	for _, r := range rows {
		seen[r.Path] = r.FileHash
	}
	files = make([]ViewedFile, len(all))
	for i, c := range all {
		h := FileHash(c)
		files[i] = ViewedFile{Path: c.Path, Hash: h, Viewed: seen[c.Path] == h}
	}
	return files, rev, nil
}

// MarkViewed marca (viewed) o desmarca archivos de la versión rev para user. Con all, todos los de la versión. Marcar una ruta
// que la versión no toca es un error y no marca ninguna.
func (s *Service) MarkViewed(ctx context.Context, p store.Project, pr Proposal, rev int, user uuid.UUID, paths []string, all, viewed bool) error {
	if len(paths) > maxViewedPaths {
		return diTexto1(textos.RevisionAgentesVistosDeUnaVez, maxViewedPaths)
	}
	files, version, err := s.ViewedFiles(ctx, p, pr, rev, user)
	if err != nil {
		return err
	}
	hashes := make(map[string]string, len(files))
	for _, f := range files {
		hashes[f.Path] = f.Hash
	}
	if all {
		paths = paths[:0:0]
		for _, f := range files {
			paths = append(paths, f.Path)
		}
	}
	if len(paths) == 0 {
		return diTexto(textos.RevisionAgentesVistosCuales)
	}
	for _, path := range paths {
		if viewed && hashes[path] == "" {
			return diTexto2(textos.RevisionAgentesVistosNoEsta, path, version)
		}
	}
	return s.inTx(ctx, func(ctx context.Context, q store.Querier) error {
		for _, path := range paths {
			var err error
			if viewed {
				err = q.UpsertProposalFileView(ctx, store.UpsertProposalFileViewParams{UserID: user, ProjectID: p.ID, Number: int32(pr.Number), Path: path, FileHash: hashes[path]})
			} else {
				err = q.DeleteProposalFileView(ctx, store.DeleteProposalFileViewParams{UserID: user, ProjectID: p.ID, Number: int32(pr.Number), Path: path})
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}
