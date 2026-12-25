package relwatch

import (
	"context"
	"errors"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/deployments"
	"jighub/internal/store"
)

// maxFixNotices acota los avisos de una sola versión.
const maxFixNotices = 200

// Fixes es el tramo de principal que estrena una versión: a quien abrió cada issue que corrigen esos cambios se le avisa.
type Fixes struct {
	Tag           string
	AfterTx, ToTx uint64 // (AfterTx, ToTx]
	Prerelease    bool
	Author        string // quien publicó: no se le avisa
}

// FixesReleased avisa de que el arreglo de cada issue del tramo salió en la versión. El tramo se apunta antes de leerlo: lo
// que no se pueda leer o mandar lo repite Sweep. El texto lleva el número y la etiqueta, nunca el título.
func (s *Service) FixesReleased(ctx context.Context, p store.Project, f Fixes) error {
	// Si no se puede apuntar, se intenta igual: solo se pierde el reintento de la lectura.
	_, queued := s.pool.Exec(ctx, `INSERT INTO release_fixes_pending (project_id, tag, after_tx, to_tx, prerelease, author)
		VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT (project_id, tag) DO UPDATE
		SET after_tx = EXCLUDED.after_tx, to_tx = EXCLUDED.to_tx, prerelease = EXCLUDED.prerelease, author = EXCLUDED.author, tried_at = now()`,
		p.ID, f.Tag, int64(f.AfterTx), int64(f.ToTx), f.Prerelease, f.Author)
	return errors.Join(queued, s.tellFixes(ctx, p, f))
}

// tellFixes lee a quién avisar, cambia el apunte del tramo por uno por persona en una sola transacción y manda los avisos. Así
// ni se pierde ninguno ni se repite el de quien ya lo tiene.
func (s *Service) tellFixes(ctx context.Context, p store.Project, f Fixes) error {
	notices, err := s.fixNotices(ctx, p, f)
	if err != nil {
		return err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		for _, n := range notices {
			if _, err := tx.Exec(ctx, `INSERT INTO release_notices_pending (project_id, user_id, subject, what, page)
				VALUES ($1, $2, $3, $4, $5) ON CONFLICT (user_id, project_id, subject) DO UPDATE SET tried_at = now()`,
				n.project, n.user, n.subject, n.what, n.page); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `DELETE FROM release_fixes_pending WHERE project_id = $1 AND tag = $2`, p.ID, f.Tag)
		return err
	})
	if err != nil {
		return err
	}
	var failed []error
	for _, n := range notices {
		failed = append(failed, s.deliver(ctx, p, n))
	}
	return errors.Join(failed...)
}

// fixNotices es a quién contar qué. Los cambios revertidos dentro del tramo y los issues sin cerrar no cuentan.
func (s *Service) fixNotices(ctx context.Context, p store.Project, f Fixes) ([]releaseNotice, error) {
	rows, err := s.q.ListIssuesOfLands(ctx, store.ListIssuesOfLandsParams{ProjectID: p.ID, AfterTx: int64(f.AfterTx), ToTx: int64(f.ToTx)})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	reverts, err := s.q.RevertsFrom(ctx, store.RevertsFromParams{ProjectID: p.ID, Since: int64(f.AfterTx) + 1})
	if err != nil {
		return nil, err
	}
	version := "la versión "
	if f.Prerelease {
		version = "la versión preliminar "
	}
	var out []releaseNotice
	seen := map[int32]bool{}
	for _, r := range rows {
		if seen[r.Number] || r.State != "closed" || len(seen) >= maxFixNotices || deployments.Undone(reverts, uint64(r.Tx), f.ToTx) {
			continue
		}
		seen[r.Number] = true
		user, handle, err := s.reporter(ctx, p.ID, r.Number)
		if err != nil {
			return nil, err
		}
		if user == uuid.Nil || handle == f.Author {
			continue
		}
		n := strconv.Itoa(int(r.Number))
		out = append(out, releaseNotice{project: p.ID, user: user, subject: "version " + f.Tag + " issue " + n,
			what: "El arreglo de #" + n + " salió en " + version + f.Tag + " de ", page: "/issues/" + n})
	}
	return out, nil
}

// reporter es la persona a quien contarle lo de un issue: quien lo abrió o, si fue un agente, quien responde por él. uuid.Nil:
// no hay a quién.
func (s *Service) reporter(ctx context.Context, project uuid.UUID, number int32) (uuid.UUID, string, error) {
	i, err := s.q.GetIssue(ctx, store.GetIssueParams{ProjectID: project, Number: number})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && i.AuthorID == nil {
		return uuid.Nil, "", nil
	} else if err != nil {
		return uuid.Nil, "", err
	}
	u, err := s.q.GetUser(ctx, *i.AuthorID)
	if err == nil && u.Kind == "agent" {
		if u.ResponsibleUserID == nil {
			return uuid.Nil, "", nil
		}
		u, err = s.q.GetUser(ctx, *u.ResponsibleUserID)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, "", nil
	} else if err != nil {
		return uuid.Nil, "", err
	}
	return u.ID, u.Handle, nil
}
