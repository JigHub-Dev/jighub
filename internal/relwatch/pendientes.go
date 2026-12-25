package relwatch

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/notify"
	"jighub/internal/store"
)

// Los avisos de versión y de arreglo publicados se apuntan antes de mandarlos y se borran al llegar: lo que no llegue lo
// repite Sweep. Un apunte que no se pudo borrar manda el aviso otra vez, y dentro de la hora se suma al que ya está.

// releaseNotice es un aviso apuntado.
type releaseNotice struct {
	project, user       uuid.UUID
	subject, what, page string
}

// deliver manda el aviso y borra su apunte. Si falla, el apunte queda para otra pasada.
func (s *Service) deliver(ctx context.Context, p store.Project, n releaseNotice) error {
	if _, err := s.notify(ctx, p, []uuid.UUID{n.user}, notify.KindRelease, n.subject, n.what, "", "", n.page); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM release_notices_pending WHERE user_id = $1 AND project_id = $2 AND subject = $3`,
		n.user, n.project, n.subject)
	return err
}

// retryFixes vuelve a leer los tramos de versión que no se pudieron leer.
func (s *Service) retryFixes(ctx context.Context) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM release_fixes_pending WHERE created_at < now() - interval '7 days'`); err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `UPDATE release_fixes_pending SET tried_at = now()
		WHERE (project_id, tag) IN (SELECT project_id, tag FROM release_fixes_pending
			WHERE tried_at < now() - interval '1 minute' ORDER BY tried_at LIMIT $1 FOR UPDATE SKIP LOCKED)
		RETURNING project_id, tag, after_tx, to_tx, prerelease, author`, perSweep)
	if err != nil {
		return err
	}
	type scan struct {
		project uuid.UUID
		f       Fixes
	}
	due, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (scan, error) {
		var d scan
		var after, to int64
		err := row.Scan(&d.project, &d.f.Tag, &after, &to, &d.f.Prerelease, &d.f.Author)
		d.f.AfterTx, d.f.ToTx = uint64(after), uint64(to)
		return d, err
	})
	if err != nil {
		return err
	}
	var failed []error
	for _, d := range due {
		p, err := s.q.GetProjectByID(ctx, d.project)
		if err == nil {
			err = s.tellFixes(ctx, p, d.f)
		}
		failed = append(failed, err)
	}
	return errors.Join(failed...)
}

// retry repite los avisos apuntados que no llegaron. Se deja pasar un minuto, para no cruzarse con el primer envío, y a la
// semana se dan por perdidos.
func (s *Service) retry(ctx context.Context) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM release_notices_pending WHERE created_at < now() - interval '7 days'`); err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `UPDATE release_notices_pending SET tried_at = now()
		WHERE (user_id, project_id, subject) IN (SELECT user_id, project_id, subject FROM release_notices_pending
			WHERE tried_at < now() - interval '1 minute' ORDER BY tried_at LIMIT $1 FOR UPDATE SKIP LOCKED)
		RETURNING project_id, user_id, subject, what, page`, perRetry)
	if err != nil {
		return err
	}
	due, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (releaseNotice, error) {
		var n releaseNotice
		return n, row.Scan(&n.project, &n.user, &n.subject, &n.what, &n.page)
	})
	if err != nil {
		return err
	}
	var failed []error
	projects := map[uuid.UUID]store.Project{}
	for _, n := range due {
		p, ok := projects[n.project]
		if !ok {
			if p, err = s.q.GetProjectByID(ctx, n.project); err != nil {
				failed = append(failed, err)
				continue
			}
			projects[n.project] = p
		}
		failed = append(failed, s.deliver(ctx, p, n))
	}
	return errors.Join(failed...)
}
